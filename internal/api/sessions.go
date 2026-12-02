package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/johnreginald/donewhen/internal/auth"
	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/store"
)

// Agent sessions (BIZ-278): Claude Code sessions with their token usage.
// `donewhen sessions push` saves them; the GETs read them for the workspace.

// sessionReq is the PUT body: one push of a session. Unknown fields are
// refused, so a client cannot send message text along by mistake.
type sessionReq struct {
	ProjectPath string              `json:"projectPath"`
	GitBranch   string              `json:"gitBranch"`
	IssueKeys   []string            `json:"issueKeys"`
	StartedAt   time.Time           `json:"startedAt"`
	EndedAt     time.Time           `json:"endedAt"`
	Messages    []sessionMessageReq `json:"messages"`
	Agents      []sessionAgentReq   `json:"agents"`
}

// sessionAgentReq is one subagent run (BIZ-282): its id, type, model and the
// short task title the coordinator gave it.
type sessionAgentReq struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Model       string `json:"model"`
}

// sessionMessageReq is the usage of one model response; id is the opaque
// message id from the transcript.
type sessionMessageReq struct {
	ID                 string    `json:"id"`
	Model              string    `json:"model"`
	At                 time.Time `json:"at"`
	Branch             string    `json:"branch"`
	InputTokens        int64     `json:"inputTokens"`
	OutputTokens       int64     `json:"outputTokens"`
	CacheReadTokens    int64     `json:"cacheReadTokens"`
	CacheWrite5mTokens int64     `json:"cacheWrite5mTokens"`
	CacheWrite1hTokens int64     `json:"cacheWrite1hTokens"`
	AgentID            string    `json:"agentId"` // the subagent run; empty for the coordinator
	// CostUSD is the importer's own cost for this message, when it knows it.
	// Absent, the server prices the message from the model table. A pointer so
	// an explicit 0 (a model a plan bills nothing for) is not read as "not
	// sent". OpenCode records a cost per message; Claude Code does not.
	CostUSD *float64 `json:"costUsd"`
}

func writeInvalidSession(w http.ResponseWriter, msg string) {
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg, "code": "invalid_session"})
}

func (s *Server) handlePutSession(w http.ResponseWriter, r *http.Request) {
	var req sessionReq
	if err := readJSON(r, &req); err != nil {
		writeInvalidSession(w, "invalid body: "+err.Error())
		return
	}
	in := models.AgentSession{
		ExternalID:  r.PathValue("externalId"),
		ProjectPath: req.ProjectPath,
		GitBranch:   req.GitBranch,
		IssueKeys:   req.IssueKeys,
		StartedAt:   req.StartedAt,
		EndedAt:     req.EndedAt,
	}
	msgs := make([]models.SessionMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		msg := models.SessionMessage{
			ID: m.ID, Model: m.Model, At: m.At, Branch: m.Branch, InputTokens: m.InputTokens, OutputTokens: m.OutputTokens,
			CacheReadTokens: m.CacheReadTokens, CacheWrite5mTokens: m.CacheWrite5mTokens, CacheWrite1hTokens: m.CacheWrite1hTokens,
			AgentID: strings.TrimSpace(m.AgentID),
		}
		if m.CostUSD != nil {
			msg.CostUSD, msg.CostGiven = *m.CostUSD, true
		}
		msgs = append(msgs, msg)
	}
	agents := make([]models.SessionAgent, 0, len(req.Agents))
	for _, a := range req.Agents {
		agents = append(agents, models.SessionAgent{ID: a.ID, Type: a.Type, Description: a.Description, Model: a.Model})
	}
	saved, err := s.svc.SaveSession(r.Context(), ws(r), in, msgs, agents, auth.ActorFrom(r.Context()))
	if errors.Is(err, store.ErrInvalid) {
		writeInvalidSession(w, strings.TrimPrefix(err.Error(), "invalid: "))
		return
	}
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	f, err := sessionFilter(r.URL.Query())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	list, err := s.store.ListSessions(r.Context(), ws(r), f)
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleSessionSummary(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f, err := sessionFilter(q)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	group := q.Get("group")
	if group == "" {
		group = store.SessionGroupDay
	}
	rows, err := s.store.SessionSummary(r.Context(), ws(r), f, group)
	if handleStoreErr(w, err) {
		return
	}
	writeJSON(w, http.StatusOK, rows)
}

// sessionFilter reads from, to, project, issue and limit. from and to take a
// date (YYYY-MM-DD, UTC) or an RFC 3339 time; a date in `to` includes that
// whole day.
func sessionFilter(q url.Values) (store.SessionFilter, error) {
	var f store.SessionFilter
	if v := q.Get("from"); v != "" {
		t, _, err := parseSessionTime(v)
		if err != nil {
			return f, errors.New("from must be a date (YYYY-MM-DD) or an RFC 3339 time")
		}
		f.From = t
	}
	if v := q.Get("to"); v != "" {
		t, isDate, err := parseSessionTime(v)
		if err != nil {
			return f, errors.New("to must be a date (YYYY-MM-DD) or an RFC 3339 time")
		}
		if isDate {
			f.Before = t.AddDate(0, 0, 1)
		} else {
			f.Before = t.Add(time.Microsecond) // inclusive at Postgres precision
		}
	}
	f.Project = q.Get("project")
	f.Issue = strings.ToUpper(strings.TrimSpace(q.Get("issue")))
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return f, errors.New("limit must be a positive number")
		}
		f.Limit = n
	}
	return f, nil
}

func parseSessionTime(v string) (t time.Time, isDate bool, err error) {
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return t, true, nil
	}
	t, err = time.Parse(time.RFC3339, v)
	return t, false, err
}
