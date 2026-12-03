package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/johnreginald/donewhen/internal/auth"
	"github.com/johnreginald/donewhen/internal/events"
	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/service"
	"github.com/johnreginald/donewhen/internal/store"
)

func (d *deps) registerContent(s *server.MCPServer) {
	// ---- comments ----
	s.AddTool(mcp.NewTool("list_comments",
		mcp.WithDescription("List comments on an issue."),
		mcp.WithString("issueId", mcp.Required(), mcp.Description("Issue id or key")),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ref, err := req.RequireString("issueId")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		wsID, err := d.scopeOne(ctx, req, issueRef(ref))
		if err != nil {
			return toolErr(err), nil
		}
		is, err := d.resolveIssueRef(ctx, wsID, ref)
		if err != nil {
			return toolErr(err), nil
		}
		comments, err := d.store.ListComments(ctx, wsID, is.ID)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(comments)
	})

	s.AddTool(mcp.NewTool("save_comment",
		mcp.WithDescription("Add a comment to an issue. kind 'decision' records a choice made on the ticket "+
			"(who decided what, and why); get_issue returns the ticket's decisions so the next agent reads them first."),
		mcp.WithString("issueId", mcp.Required(), mcp.Description("Issue id or key")),
		mcp.WithString("body", mcp.Required(), mcp.Description("Markdown comment body")),
		mcp.WithString("kind", mcp.Enum("comment", "decision"), mcp.Description("comment (default) or decision")),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ref, err := req.RequireString("issueId")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		body, err := req.RequireString("body")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		wsID, err := d.scopeOne(ctx, req, issueRef(ref))
		if err != nil {
			return toolErr(err), nil
		}
		is, err := d.resolveIssueRef(ctx, wsID, ref)
		if err != nil {
			return toolErr(err), nil
		}
		c, err := d.svc.AddCommentKind(ctx, wsID, is.ID, body, auth.ActorAI, req.GetString("kind", models.CommentKindComment))
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(c)
	})

	// ---- documents ----
	s.AddTool(mcp.NewTool("list_documents",
		mcp.WithDescription("List markdown documents, newest-updated first, optionally attached to a project, issue, "+
			"or initiative. Rows carry no body; use get_document to read one."),
		mcp.WithString("project", mcp.Description("Project id filter")),
		mcp.WithString("issue", mcp.Description("Issue id or key filter")),
		mcp.WithString("initiative", mcp.Description("Initiative id filter")),
		limitArg(),
		verboseArg(),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		wsIDs, err := d.scopeAll(ctx, req)
		if err != nil {
			return toolErr(err), nil
		}
		issueID := req.GetString("issue", "")
		if issueID != "" && !isUUID(issueID) {
			wsID, err := d.scopeOne(ctx, req, issueRef(issueID))
			if err != nil {
				return toolErr(err), nil
			}
			is, err := d.resolveIssueRef(ctx, wsID, issueID)
			if err != nil {
				return toolErr(err), nil
			}
			issueID = is.ID
		}
		docs, err := d.store.ListDocuments(ctx, "", store.DocFilter{
			WorkspaceIDs: wsIDs,
			ProjectID:    req.GetString("project", ""),
			IssueID:      issueID,
			InitiativeID: req.GetString("initiative", ""),
		})
		if err != nil {
			return toolErr(err), nil
		}
		limit := listLimit(req)
		if req.GetBool("verbose", false) {
			return jsonResult(page("documents", docs, limit))
		}
		return jsonResult(page("documents", documentRows(docs), limit))
	})

	s.AddTool(mcp.NewTool("get_document",
		mcp.WithDescription("Get a document by id."),
		mcp.WithString("id", mcp.Required(), mcp.Description("Document id")),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		wsID, err := d.scopeOne(ctx, req, documentRef(id))
		if err != nil {
			return toolErr(err), nil
		}
		doc, err := d.store.GetDocument(ctx, wsID, id)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(doc)
	})

	s.AddTool(mcp.NewTool("save_document",
		mcp.WithDescription("Write an engineering document to the knowledge base (create: omit id; update: pass id). "+
			"Documents are AI-authored: after implementing or changing something, record it here and attach it to the "+
			"issue you worked on (and/or its project).\n\n"+
			"Recommended structure for an implementation doc (type 'change'):\n"+
			"# <Feature / change title>\n"+
			"## Summary — what changed and why, in 2-3 sentences.\n"+
			"## How it works — the mechanism; INCLUDE a ```mermaid diagram of the flow.\n"+
			"## Key files — the files/functions that matter, as a list.\n"+
			"## Decisions — trade-offs taken and why.\n"+
			"## Related — issue keys, other docs.\n\n"+
			"Use type 'feature' for an evergreen feature/area doc, 'decision' for an ADR, 'overview' for a system map, "+
			"'reference' otherwise."),
		mcp.WithString("id", mcp.Description("Document id to update; omit to create")),
		mcp.WithString("title", mcp.Description("Document title")),
		mcp.WithString("body", mcp.Description("Markdown body (use the recommended structure; include a ```mermaid diagram)")),
		mcp.WithString("type", mcp.Description("feature | change | decision | reference | overview (default: change)")),
		mcp.WithString("issue", mcp.Description("Attach to this issue (ticket) id or key — do this for implementation docs")),
		mcp.WithString("project", mcp.Description("Attach to this project (epic) id")),
		mcp.WithString("initiative", mcp.Description("Attach to this initiative id")),
		mcp.WithArray("labels", mcp.Description("Label names (exclusive groups enforced)"),
			mcp.Items(map[string]any{"type": "string"})),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		wsID, err := d.scopeOne(ctx, req, documentRef(req.GetString("id", "")), issueRef(req.GetString("issue", "")),
			projectRef(req.GetString("project", "")), iniRef(req.GetString("initiative", "")))
		if err != nil {
			return toolErr(err), nil
		}
		// An issue ref that does not resolve is an error: the raw key must never
		// reach the store as an id.
		var issueID *string
		if raw := req.GetString("issue", ""); raw != "" {
			is, err := d.resolveIssueRef(ctx, wsID, raw)
			if err != nil {
				return toolErr(err), nil
			}
			issueID = &is.ID
		} else if argString(req, "issue") != nil {
			issueID = argString(req, "issue") // "": detach
		}
		var labels store.DocLabels
		if names := stringSlice(req, "labels"); names != nil {
			labels = store.DocLabels{Set: true, Names: names}
		}
		var saved models.Document
		if id := req.GetString("id", ""); id != "" {
			// Update: only the keys actually sent are changed.
			saved, err = d.store.UpdateDocument(ctx, wsID, id, store.DocumentPatch{
				Title:        argString(req, "title"),
				BodyMD:       argString(req, "body"),
				Type:         argString(req, "type"),
				IssueID:      issueID,
				ProjectID:    argString(req, "project"),
				InitiativeID: argString(req, "initiative"),
				Labels:       labels,
			})
		} else {
			typ := req.GetString("type", "")
			if typ == "" {
				typ = "change"
			}
			saved, err = d.store.CreateDocument(ctx, wsID, models.Document{
				Title:        req.GetString("title", ""),
				BodyMD:       req.GetString("body", ""),
				Type:         typ,
				Author:       "ai",
				ProjectID:    strp(req.GetString("project", "")),
				IssueID:      issueID,
				InitiativeID: strp(req.GetString("initiative", "")),
			}, labels)
		}
		if err != nil {
			return toolErr(err), nil
		}
		// Live: the web Artifacts list refreshes on this without a reload.
		d.svc.Bus.Publish(events.Event{Type: events.DocumentSaved, WorkspaceID: wsID, Actor: saved.Author, Document: &saved})
		return jsonResult(saved)
	})

	s.AddTool(mcp.NewTool("delete_document",
		mcp.WithDescription("Delete a document by id. Irreversible; pass the document id from list_documents or get_document."),
		mcp.WithString("id", mcp.Required(), mcp.Description("Document id")),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireString("id")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		wsID, err := d.scopeOne(ctx, req, documentRef(id))
		if err != nil {
			return toolErr(err), nil
		}
		if err := d.store.DeleteDocument(ctx, wsID, id); err != nil {
			return toolErr(err), nil
		}
		d.svc.Bus.Publish(events.Event{Type: events.DocumentDeleted, WorkspaceID: wsID, DocumentID: id})
		return jsonResult(map[string]string{"status": "deleted", "id": id})
	})

	// ---- handoff ----
	s.AddTool(mcp.NewTool("get_handoff",
		mcp.WithDescription("Read a project's handoff: the note the last session left for the next one. "+
			"Call it at the start of a session. Returns the latest version (or the one you name) with its "+
			"body, summary, actor, time and version number, plus `rules` and `template`: the format every "+
			"handoff must follow (six fixed sections, 150 lines, 12,000 characters)."),
		mcp.WithString("initiative", mcp.Required(), mcp.Description("Project (initiative) id or name")),
		mcp.WithNumber("version", mcp.Description("Version number; omit for the latest")),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ref, err := req.RequireString("initiative")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		wsID, ini, err := d.findInitiative(ctx, req, ref)
		if err != nil {
			return toolErr(err), nil
		}
		version := 0
		if v := argInt(req, "version"); v != nil {
			version = *v
		}
		h, err := d.store.GetHandoff(ctx, wsID, ini.ID, version)
		if errors.Is(err, store.ErrNotFound) && version == 0 {
			return jsonResult(map[string]any{"handoff": nil, "hint": "No handoff yet. Use save_handoff.",
				"rules": service.HandoffRules, "template": service.HandoffTemplate()})
		}
		if errors.Is(err, store.ErrNotFound) {
			return mcp.NewToolResultError(fmt.Sprintf("handoff version %d not found for %s", version, ini.Name)), nil
		}
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(struct {
			models.Handoff
			Rules    string `json:"rules"`
			Template string `json:"template"`
		}{h, service.HandoffRules, service.HandoffTemplate()})
	})

	s.AddTool(mcp.NewTool("save_handoff",
		mcp.WithDescription("Save a project's handoff as a new version. Call it at the end of a session with the "+
			"FULL updated text (not a diff): the latest version replaces the old one, which stays in the history. "+
			"The body must follow the template from get_handoff (six fixed sections, at most 150 lines and 12,000 "+
			"characters), or the save is refused. Only the coordinator saves; builders write ticket comments."),
		mcp.WithString("initiative", mcp.Required(), mcp.Description("Project (initiative) id or name")),
		mcp.WithString("body", mcp.Required(), mcp.Description("The whole handoff, as Markdown (at most 200,000 characters)")),
		mcp.WithString("summary", mcp.Required(), mcp.Description("One line: what changed in this version (at most 200 characters)")),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ref, err := req.RequireString("initiative")
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		wsID, ini, err := d.findInitiative(ctx, req, ref)
		if err != nil {
			return toolErr(err), nil
		}
		h, err := d.svc.SaveHandoff(ctx, wsID, ini.ID, req.GetString("body", ""), req.GetString("summary", ""), "ai", false)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(map[string]any{"version": h.Version, "initiative": ini.Name, "done_tickets": h.DoneTickets})
	})

	// ---- coverage ----
	s.AddTool(mcp.NewTool("list_issues_missing_docs",
		mcp.WithDescription("List completed (Done) issues that have no attached document yet — the gaps in the "+
			"engineering journal, newest first. Write an implementation doc for each with save_document."),
		limitArg(),
		verboseArg(),
		wsArg(),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		wsIDs, err := d.scopeAll(ctx, req)
		if err != nil {
			return toolErr(err), nil
		}
		issues, err := d.store.IssuesMissingDocs(ctx, wsIDs)
		if err != nil {
			return toolErr(err), nil
		}
		// The gap worth closing is the one just made. Issue numbers are per
		// workspace, so only the update time orders them across workspaces.
		slices.SortFunc(issues, func(a, b models.Issue) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
		return d.issueList(ctx, req, wsIDs, issues, listLimit(req))
	})

	// ---- user ----
	s.AddTool(mcp.NewTool("get_user",
		mcp.WithDescription("Get the current (single) user."),
	), func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		u, err := d.store.FirstUser(ctx)
		if err != nil {
			return toolErr(err), nil
		}
		return jsonResult(u)
	})
}

// findInitiative resolves an initiative named by id or name in the workspaces
// this call can reach (or the one it names).
func (d *deps) findInitiative(ctx context.Context, req mcp.CallToolRequest, ref string) (string, models.Initiative, error) {
	wsIDs, err := d.scopeAll(ctx, req)
	if err != nil {
		return "", models.Initiative{}, err
	}
	return d.store.FindInitiative(ctx, wsIDs, ref)
}
