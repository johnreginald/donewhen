package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/models"
	"github.com/johnreginald/donewhen/internal/store"
)

func TestDeleteDocument(t *testing.T) {
	e := newEnv(t)
	uid := e.user()
	w := e.workspace(uid)
	ctx := e.ctxFor(uid, w.ID)
	bg := context.Background()

	out, isErr := e.call(ctx, "save_document", map[string]any{"title": "temp", "body": "bye"})
	if isErr {
		t.Fatal(out)
	}
	var doc models.Document
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}

	out, isErr = e.call(ctx, "delete_document", map[string]any{"id": doc.ID})
	if isErr {
		t.Fatal(out)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got["status"] != "deleted" || got["id"] != doc.ID {
		t.Fatalf("delete result: %+v", got)
	}
	if _, err := e.store.GetDocument(bg, w.ID, doc.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("get after delete: %v", err)
	}

	out, isErr = e.call(ctx, "delete_document", map[string]any{"id": doc.ID})
	if !isErr || !strings.Contains(strings.ToLower(out), "not found") {
		t.Fatalf("second delete: err=%v %s", isErr, out)
	}
}
