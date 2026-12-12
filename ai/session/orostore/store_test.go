package orostore

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/runa/ai/session"
	_ "modernc.org/sqlite"
)

func TestStorePersistsOwnedSessionsAndNativeMessages(t *testing.T) {
	ctx := context.Background()
	store := testStore(t, ":memory:")
	if err := store.Create(ctx, session.Session{ID: "s-1", OwnerID: "u-1", Title: "Support", Model: "openai/gpt"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetModel(ctx, "u-1", "s-1", "anthropic/claude"); err != nil {
		t.Fatal(err)
	}
	value, err := store.Get(ctx, "u-1", "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if value.Model != "anthropic/claude" || value.Title != "Support" {
		t.Fatalf("session = %#v", value)
	}
	if _, err := store.Get(ctx, "u-2", "s-1"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("cross-owner read = %v", err)
	}
	if err := store.SetModel(ctx, "u-2", "s-1", "openai/gpt"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("cross-owner model update = %v", err)
	}
	if err := store.Append(ctx, "u-1", "s-1", schema.UserMessage("hello")); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, "u-1", "s-1", schema.AssistantMessage("world", nil)); err != nil {
		t.Fatal(err)
	}
	history, err := store.History(ctx, "u-1", "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 || history[0].Sequence != 1 || history[0].Value.Content != "hello" || history[1].Sequence != 2 || history[1].Value.Content != "world" {
		t.Fatalf("history = %#v", history)
	}

	checkpoints := &Checkpoints{DB: store.DB}
	checkpoint := []byte{0, 1, 2, 255}
	if err := checkpoints.Set(ctx, "s-1", checkpoint); err != nil {
		t.Fatal(err)
	}
	checkpoint[0] = 9
	stored, exists, err := checkpoints.Get(ctx, "s-1")
	if err != nil || !exists || stored[0] != 0 || stored[3] != 255 {
		t.Fatalf("checkpoint = %v, %v, %v", stored, exists, err)
	}
	if err := checkpoints.Set(ctx, "s-1", []byte{3, 4}); err != nil {
		t.Fatal(err)
	}
	stored, exists, err = checkpoints.Get(ctx, "s-1")
	if err != nil || !exists || len(stored) != 2 || stored[0] != 3 {
		t.Fatalf("updated checkpoint = %v, %v, %v", stored, exists, err)
	}
	if err := checkpoints.Delete(ctx, "s-1"); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := checkpoints.Get(ctx, "s-1"); err != nil || exists {
		t.Fatalf("deleted checkpoint exists = %v, err = %v", exists, err)
	}
}

func TestSessionMutationJoinsOuterTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	store := testStore(t, t.TempDir()+"/sessions.db")
	if err := store.Create(ctx, session.Session{ID: "s", OwnerID: "u"}); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	err := store.DB.TransactionContext(ctx, func(txCtx context.Context) error {
		if err := store.Append(txCtx, "u", "s", schema.UserMessage("temporary")); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	history, err := store.History(ctx, "u", "s")
	if err != nil || len(history) != 0 {
		t.Fatalf("rolled back history length=%d err=%v", len(history), err)
	}
}

func TestReplaceAndEditHistoryAcrossBatches(t *testing.T) {
	ctx := t.Context()
	store := testStore(t, ":memory:")
	if err := store.Create(ctx, session.Session{ID: "s", OwnerID: "owner"}); err != nil {
		t.Fatal(err)
	}
	messages := make([]*schema.Message, 67)
	for i := range messages {
		messages[i] = schema.AssistantMessage("answer", nil)
	}
	messages[0].Extra = map[string]any{"id": "selected"}
	messages[1].Extra = map[string]any{"id": "selected"}
	if err := store.ReplaceHistory(ctx, "owner", "s", messages); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateExtra(ctx, "owner", "s", "selected", "score", true); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, "owner", "s", schema.UserMessage("next")); err != nil {
		t.Fatal(err)
	}
	rows, err := store.History(ctx, "owner", "s")
	if err != nil || len(rows) != 68 || rows[0].Value.Extra["score"] != nil || rows[1].Value.Extra["score"] != true || rows[67].Sequence != 68 {
		t.Fatal(err, len(rows))
	}
}

func testStore(t *testing.T, path string) *Store {
	t.Helper()
	ctx := t.Context()
	db, err := oro.Open(oro.Config{Connections: map[string]oro.ConnectionConfig{"default": {Driver: sqlite.Open(path)}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(context.Background()) })
	if err := db.Register(Models()...); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}
	return &Store{DB: db}
}

func TestAdministrativeSessionReads(t *testing.T) {
	store := testStore(t, ":memory:")
	ctx := t.Context()
	now := time.Now().UTC()
	for _, v := range []session.Session{{ID: "one", OwnerID: "first", Title: "support ticket", UpdatedAt: now}, {ID: "two", OwnerID: "second", Title: "ticket", UpdatedAt: now}, {ID: "three", OwnerID: "second", Title: "other", UpdatedAt: now}} {
		if err := store.Create(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	for offset, id := range []string{"two", "one"} {
		rows, total, err := store.ListAll(ctx, " ticket ", 1, offset)
		if err != nil || total != 2 || len(rows) != 1 || rows[0].ID != id {
			t.Fatalf("page %d: %+v, total=%d, err=%v", offset, rows, total, err)
		}
	}
	if row, err := store.FindByID(ctx, "two"); err != nil || row == nil || row.OwnerID != "second" {
		t.Fatalf("record: %+v, err=%v", row, err)
	}
	if row, err := store.FindByID(ctx, "missing"); err != nil || row != nil {
		t.Fatalf("missing: %+v, err=%v", row, err)
	}
}
