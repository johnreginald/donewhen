package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/johnreginald/donewhen/internal/models"

	_ "modernc.org/sqlite"
)

// `donewhen sessions push --opencode` reads OpenCode's own database and sends
// each top-level session as PUT /api/sessions/{id}. It sends numbers and
// metadata only: every field is fetched with SQL json_extract, so message text,
// tool input and tool output are never decoded, in the database or in this
// process.
//
// OpenCode records no git branch (checked against every table and payload), so
// no message carries one and none earns a ticket key from a branch. A key comes
// from a run's description instead: a child session's title ("Research and plan
// MMY-61"), which the server reads. OpenCode's child sessions are its runs, the
// same shape as Claude Code's subagent transcripts.
//
// The cost is the one OpenCode recorded per message, sent as costUsd when it is
// not zero. OpenCode prices by plan, not by list price: a token its plan covers
// is recorded at $0, which means "nothing to charge here", not "this had no
// price". So a 0 is left to the server, which prices the model from its table
// when it knows it. A model the table does not know still costs 0.
//
// A model a plan includes and that should be billed at its list price needs a
// row in internal/models/prices.go — see Cost in docs/SESSIONS.md.

// maxAgentType matches the server's limit on a run's type, so a long agent
// name is cut instead of failing the push.
const maxAgentType = 100

// opencodeDBPath is OpenCode's database: $XDG_DATA_HOME/opencode/opencode.db,
// else ~/.local/share/opencode/opencode.db.
func opencodeDBPath(env func(string) string) string {
	dir := env("XDG_DATA_HOME")
	if dir == "" {
		home := env("HOME")
		if home == "" {
			home, _ = os.UserHomeDir()
		}
		if home == "" {
			return ""
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "opencode", "opencode.db")
}

// openOpencodeDB opens the database read-only: the importer must never write to
// a file a running OpenCode owns. A read-only connection still maps the WAL, so
// a session written moments ago is visible.
func openOpencodeDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// ocSession is one session_v2 row as the importer reads it.
type ocSession struct {
	id, parent, agent, title, directory, model string
	updated                                    time.Time
}

// ms is the epoch milliseconds of an OpenCode timestamp. Zero stays zero: the
// message then carries no time, which the server accepts.
func ms(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.UnixMilli(v).UTC()
}

// cutRunes shortens s to at most n runes.
func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// modelName is the model id the price table knows: `provider/model`, so two
// providers serving one id at different prices stay apart.
func modelName(provider, model string) string {
	if provider == "" || model == "" {
		return model
	}
	return provider + "/" + model
}

// readOpencodeSessions reads every session row. The database holds a few
// hundred, so this is one cheap query however long the history is.
func readOpencodeSessions(ctx context.Context, db *sql.DB) (map[string]ocSession, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT id, coalesce(parent_id, ''), coalesce(agent, ''), coalesce(title, ''), coalesce(directory, ''),
			coalesce(json_extract(model, '$.providerID'), ''), coalesce(json_extract(model, '$.id'), ''),
			coalesce(time_updated, 0)
		FROM session_v2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]ocSession{}
	for rows.Next() {
		var s ocSession
		var provider, model string
		var updated int64
		if err := rows.Scan(&s.id, &s.parent, &s.agent, &s.title, &s.directory, &provider, &model, &updated); err != nil {
			return nil, err
		}
		s.model = modelName(provider, model)
		s.updated = ms(updated)
		out[s.id] = s
	}
	return out, rows.Err()
}

// ocIDChunk is how many session ids one query names. SQLite takes 999
// parameters by default.
const ocIDChunk = 200

// readOpencodeMessages reads the model responses of the given sessions, keyed
// by session, oldest first. A row with no model id or no time is skipped: the
// server refuses a message without a model. Reasoning tokens count as output,
// which is what these providers charge for them.
func readOpencodeMessages(ctx context.Context, db *sql.DB, ids []string) (map[string][]models.SessionMessage, error) {
	out := map[string][]models.SessionMessage{}
	for start := 0; start < len(ids); start += ocIDChunk {
		end := min(start+ocIDChunk, len(ids))
		batch := ids[start:end]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		rows, err := db.QueryContext(ctx, `
			SELECT session_id, id,
				coalesce(json_extract(data, '$.model.providerID'), ''), coalesce(json_extract(data, '$.model.id'), ''),
				coalesce(json_extract(data, '$.tokens.input'), 0),
				coalesce(json_extract(data, '$.tokens.output'), 0),
				coalesce(json_extract(data, '$.tokens.reasoning'), 0),
				coalesce(json_extract(data, '$.tokens.cache.read'), 0),
				coalesce(json_extract(data, '$.tokens.cache.write'), 0),
				coalesce(json_extract(data, '$.cost'), 0),
				coalesce(json_extract(data, '$.time.created'), 0)
			FROM session_message
			WHERE type = 'assistant' AND json_extract(data, '$.tokens') IS NOT NULL
				AND session_id IN (`+placeholders(len(batch))+`)
			ORDER BY time_created, id`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var sid, id, provider, model string
			var in, output, reasoning, cacheRead, cacheWrite, created int64
			var cost float64
			if err := rows.Scan(&sid, &id, &provider, &model, &in, &output, &reasoning,
				&cacheRead, &cacheWrite, &cost, &created); err != nil {
				rows.Close()
				return nil, err
			}
			if model == "" {
				continue
			}
			out[sid] = append(out[sid], models.SessionMessage{
				ID: id, Model: modelName(provider, model), At: ms(created),
				InputTokens: in, OutputTokens: output + reasoning,
				CacheReadTokens: cacheRead, CacheWrite5mTokens: cacheWrite,
				CostUSD: cost, CostGiven: cost != 0,
			})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// placeholders is `?,?,?` for n values.
func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// readOpencodePushes reads every top-level session that ran since sinceT (all
// of them when sinceT is zero), with its runs' messages. No message of another
// top-level session is ever included, so each message is claimed once.
func readOpencodePushes(ctx context.Context, db *sql.DB, sinceT time.Time) ([]pending, error) {
	sessions, err := readOpencodeSessions(ctx, db)
	if err != nil {
		return nil, err
	}
	kids := map[string][]string{}
	var roots []string
	for id, s := range sessions {
		if s.parent != "" && sessions[s.parent].id != "" {
			kids[s.parent] = append(kids[s.parent], id)
			continue
		}
		roots = append(roots, id)
	}
	sort.Strings(roots)
	for _, k := range kids {
		sort.Strings(k)
	}

	// The root and every run under it, root first, in a stable order. A run
	// whose parent is missing from the file is a top-level session itself.
	tree := map[string][]string{}
	var wanted []string
	for _, r := range roots {
		ids := []string{r}
		for i := 0; i < len(ids); i++ {
			ids = append(ids, kids[ids[i]]...)
		}
		latest := sessions[r].updated
		for _, id := range ids {
			if sessions[id].updated.After(latest) {
				latest = sessions[id].updated
			}
		}
		if !sinceT.IsZero() && latest.Before(sinceT) {
			continue
		}
		tree[r] = ids
		wanted = append(wanted, ids...)
	}

	byID, err := readOpencodeMessages(ctx, db, wanted)
	if err != nil {
		return nil, err
	}
	var out []pending
	for _, r := range roots {
		ids, ok := tree[r]
		if !ok {
			continue
		}
		var all []models.SessionMessage
		var agents []agentPayload
		for i, id := range ids {
			agent := ""
			if i > 0 { // a child session is a run of the top-level one
				agent = id
				agents = append(agents, ocAgent(sessions[id]))
			}
			for _, m := range byID[id] {
				m.AgentID = agent
				all = append(all, m)
			}
		}
		if len(all) == 0 {
			continue
		}
		sort.SliceStable(all, func(i, j int) bool { return all[i].At.Before(all[j].At) })
		started, ended := ocRange(all, sessions[r])
		if started.IsZero() || ended.IsZero() {
			continue // the server needs both
		}
		out = append(out, pending{
			session: models.AgentSession{
				ExternalID: r, ProjectPath: sessions[r].directory, StartedAt: started, EndedAt: ended,
			},
			msgs: all, agents: agents, label: r,
		})
	}
	return out, nil
}

// pushOpencode sends every OpenCode session that ran since sinceT, and returns
// the exit code: 0 when every session was sent, 1 on a read or push failure.
func pushOpencode(ctx context.Context, client pushClient, path string, sinceT time.Time, stdout, stderr io.Writer) int {
	db, err := openOpencodeDB(path)
	if err != nil {
		fmt.Fprintf(stderr, "open %s: %v\n", path, err)
		return 1
	}
	defer db.Close()
	list, err := readOpencodePushes(ctx, db, sinceT)
	if err != nil {
		fmt.Fprintf(stderr, "read %s: %v\n", path, err)
		return 1
	}
	return pushAll(ctx, client, stdout, stderr, list)
}

// ocAgent is one child session as a run: its id, its agent name and the title
// the parent gave it, which may name the ticket.
func ocAgent(s ocSession) agentPayload {
	return agentPayload{
		ID:          s.id,
		Type:        cutRunes(strings.TrimSpace(s.agent), maxAgentType),
		Description: cutRunes(strings.TrimSpace(s.title), maxAgentDescription),
		Model:       s.model,
	}
}

// ocRange is the time of the first and last message, falling back to the
// session's own updated time when no message carries one.
func ocRange(msgs []models.SessionMessage, s ocSession) (started, ended time.Time) {
	for _, m := range msgs {
		if m.At.IsZero() {
			continue
		}
		if started.IsZero() || m.At.Before(started) {
			started = m.At
		}
		if m.At.After(ended) {
			ended = m.At
		}
	}
	if !s.updated.IsZero() {
		if started.IsZero() {
			started = s.updated
		}
		if ended.IsZero() {
			ended = s.updated
		}
	}
	return started, ended
}
