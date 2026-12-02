package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// The OpenCode importer: a synthetic database with the columns it reads.

// ocTestDB builds a database with the two tables the importer queries.
func ocTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "opencode.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	for _, ddl := range []string{
		`CREATE TABLE session_v2 (id text PRIMARY KEY, parent_id text, agent text, title text, directory text,
			model text, time_updated integer NOT NULL)`,
		`CREATE TABLE session_message (id text PRIMARY KEY, session_id text NOT NULL, type text NOT NULL,
			time_created integer NOT NULL, data text NOT NULL)`,
	} {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("schema: %v", err)
		}
	}
	return db
}

func ocAddSession(t *testing.T, db *sql.DB, id, parent, agent, title, dir, model string, updated int64) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO session_v2 (id, parent_id, agent, title, directory, model, time_updated)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, parent, agent, title, dir, model, updated); err != nil {
		t.Fatalf("session %s: %v", id, err)
	}
}

func ocAddMessage(t *testing.T, db *sql.DB, id, session, kind string, created int64, data string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO session_message (id, session_id, type, time_created, data) VALUES (?, ?, ?, ?, ?)`,
		id, session, kind, created, data); err != nil {
		t.Fatalf("message %s: %v", id, err)
	}
}

// ocAssistant is the data payload of one model response.
func ocAssistant(provider, model string, in, out, reasoning, cacheRead, cacheWrite int64, cost float64, created int64) string {
	return `{"type":"assistant","model":{"providerID":"` + provider + `","id":"` + model + `"},` +
		`"cost":` + strconv.FormatFloat(cost, 'f', -1, 64) + `,"tokens":{"input":` + i64(in) + `,"output":` + i64(out) +
		`,"reasoning":` + i64(reasoning) + `,"cache":{"read":` + i64(cacheRead) + `,"write":` + i64(cacheWrite) +
		`}},"time":{"created":` + i64(created) + `}}`
}

// i64 is a number in JSON.
func i64(v int64) string {
	return string(strconv.AppendInt(nil, v, 10))
}

// ocFixture is one root session with a run under it, and noise the importer
// must ignore.
func ocFixture(t *testing.T) *sql.DB {
	t.Helper()
	db := ocTestDB(t)
	const t1, t2 = int64(1796189351000), int64(1796189359000)
	ocAddSession(t, db, "ses_root", "", "build", "Setup donewhen mcp in opencode", "/Users/dev/app",
		`{"id":"deepseek-v4.1-flash","providerID":"opencode-go"}`, t2)
	ocAddSession(t, db, "ses_run", "ses_root", "composer-researcher", "Research and plan BIZ-278",
		"/Users/dev/app", `{"id":"deepseek-v4.1-flash","providerID":"opencode-go"}`, t2)
	ocAddMessage(t, db, "msg_a", "ses_root", "assistant", t1,
		ocAssistant("opencode-go", "deepseek-v4.1-flash", 100, 10, 5, 1000, 7, 0.5, t1))
	// A child session's response, later than the root's.
	ocAddMessage(t, db, "msg_b", "ses_run", "assistant", t2,
		ocAssistant("opencode-go", "deepseek-v4.1-flash", 200, 20, 0, 0, 0, 0, t2))
	// Noise: a user turn, and an assistant row still streaming with no tokens.
	ocAddMessage(t, db, "msg_user", "ses_root", "user", t1, `{"role":"user","time":{"created":`+i64(t1)+`}}`)
	ocAddMessage(t, db, "msg_partial", "ses_root", "assistant", t1, `{"model":{"id":"x","providerID":"p"},"content":[]}`)
	return db
}

func TestOpencodePushes(t *testing.T) {
	list, err := readOpencodePushes(context.Background(), ocFixture(t), time.Time{})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("pushes = %d, want 1 (a run folds into its top-level session)", len(list))
	}
	p := list[0]
	if p.session.ExternalID != "ses_root" || p.session.ProjectPath != "/Users/dev/app" {
		t.Fatalf("session = %+v", p.session)
	}
	if len(p.msgs) != 2 {
		t.Fatalf("messages = %d, want 2 (no user turn, no tokenless row)", len(p.msgs))
	}
	// Oldest first, and the run's message names its run.
	if p.msgs[0].ID != "msg_a" || p.msgs[1].ID != "msg_b" {
		t.Fatalf("order = %s, %s", p.msgs[0].ID, p.msgs[1].ID)
	}
	if p.msgs[0].AgentID != "" || p.msgs[1].AgentID != "ses_run" {
		t.Fatalf("agent ids = %q, %q", p.msgs[0].AgentID, p.msgs[1].AgentID)
	}
	// Reasoning counts as output; the cost is OpenCode's own, not the table's.
	if p.msgs[0].OutputTokens != 15 || p.msgs[0].InputTokens != 100 || p.msgs[0].CacheReadTokens != 1000 {
		t.Fatalf("tokens = %+v", p.msgs[0])
	}
	if !p.msgs[0].CostGiven || p.msgs[0].CostUSD != 0.5 {
		t.Fatalf("cost = %+v", p.msgs[0])
	}
	// OpenCode recorded nothing for this one (a plan covered it), so the price
	// is left to the server's model table.
	if p.msgs[1].CostGiven || p.msgs[1].CostUSD != 0 {
		t.Fatalf("zero cost must not be sent as a cost = %+v", p.msgs[1])
	}
	if p.msgs[0].Model != "opencode-go/deepseek-v4.1-flash" {
		t.Fatalf("model = %q", p.msgs[0].Model)
	}
	// No branch anywhere: OpenCode records none.
	if p.session.GitBranch != "" || p.msgs[0].Branch != "" {
		t.Fatalf("branch = %q / %q", p.session.GitBranch, p.msgs[0].Branch)
	}
	// The range is the first and last message.
	if !p.session.StartedAt.Equal(time.UnixMilli(1796189351000).UTC()) ||
		!p.session.EndedAt.Equal(time.UnixMilli(1796189359000).UTC()) {
		t.Fatalf("range = %v .. %v", p.session.StartedAt, p.session.EndedAt)
	}
	if len(p.agents) != 1 {
		t.Fatalf("agents = %+v", p.agents)
	}
	a := p.agents[0]
	if a.ID != "ses_run" || a.Type != "composer-researcher" || a.Description != "Research and plan BIZ-278" {
		t.Fatalf("agent = %+v", a)
	}
}

func TestOpencodeSinceSkipsQuietSessions(t *testing.T) {
	db := ocFixture(t)
	after := time.UnixMilli(1796189359500).UTC() // past every row
	if list, err := readOpencodePushes(context.Background(), db, after); err != nil || len(list) != 0 {
		t.Fatalf("pushes after = %d (%v), want 0", len(list), err)
	}
	before := time.UnixMilli(1796189350000).UTC()
	if list, err := readOpencodePushes(context.Background(), db, before); err != nil || len(list) != 1 {
		t.Fatalf("pushes before = %d (%v), want 1", len(list), err)
	}
}

func TestOpencodeFoldsGrandchildrenIntoTheRoot(t *testing.T) {
	db := ocTestDB(t)
	const t1 = int64(1796189351000)
	ocAddSession(t, db, "ses_root", "", "build", "Root", "/Users/dev/app", `{"id":"m","providerID":"p"}`, t1)
	ocAddSession(t, db, "ses_run", "ses_root", "onboarding", "Onboard the repo", "/Users/dev/app", `{"id":"m","providerID":"p"}`, t1)
	ocAddSession(t, db, "ses_deep", "ses_run", "explore", "Explore the codebase", "/Users/dev/app", `{"id":"m","providerID":"p"}`, t1)
	ocAddMessage(t, db, "msg_root", "ses_root", "assistant", t1, ocAssistant("p", "m", 1, 1, 0, 0, 0, 0, t1))
	ocAddMessage(t, db, "msg_run", "ses_run", "assistant", t1, ocAssistant("p", "m", 1, 1, 0, 0, 0, 0, t1))
	ocAddMessage(t, db, "msg_deep", "ses_deep", "assistant", t1, ocAssistant("p", "m", 1, 1, 0, 0, 0, 0, t1))

	list, err := readOpencodePushes(context.Background(), db, time.Time{})
	if err != nil || len(list) != 1 {
		t.Fatalf("pushes = %d (%v), want 1", len(list), err)
	}
	if got := len(list[0].msgs); got != 3 {
		t.Fatalf("messages = %d, want 3", got)
	}
	if got := len(list[0].agents); got != 2 {
		t.Fatalf("agents = %d, want 2", got)
	}
	byID := map[string]string{}
	for _, m := range list[0].msgs {
		byID[m.ID] = m.AgentID
	}
	if byID["msg_root"] != "" || byID["msg_run"] != "ses_run" || byID["msg_deep"] != "ses_deep" {
		t.Fatalf("agent ids = %+v", byID)
	}
}

func TestOpencodeSkipsARowWithoutAModel(t *testing.T) {
	db := ocTestDB(t)
	const t1 = int64(1796189351000)
	ocAddSession(t, db, "ses_root", "", "build", "Root", "/dev/app", `{"id":"m","providerID":"p"}`, t1)
	ocAddMessage(t, db, "msg_bad", "ses_root", "assistant", t1,
		`{"tokens":{"input":5,"output":5},"time":{"created":`+i64(t1)+`}}`)
	list, err := readOpencodePushes(context.Background(), db, time.Time{})
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(list) != 0 {
		t.Fatalf("pushes = %d, want 0 (the server refuses a message without a model)", len(list))
	}
}

func TestOpencodeDBPath(t *testing.T) {
	env := func(m map[string]string) func(string) string {
		return func(k string) string { return m[k] }
	}
	if got := opencodeDBPath(env(map[string]string{"HOME": "/home/dev"})); got != "/home/dev/.local/share/opencode/opencode.db" {
		t.Fatalf("path = %q", got)
	}
	if got := opencodeDBPath(env(map[string]string{"HOME": "/home/dev", "XDG_DATA_HOME": "/data"})); got != "/data/opencode/opencode.db" {
		t.Fatalf("xdg path = %q", got)
	}
}
