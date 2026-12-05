package orostore

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/runa/ai/session"
	_ "modernc.org/sqlite"
)

func TestStorePersistsOwnedSessionsAndNativeMessages(t *testing.T) {
	ctx := context.Background()
	db, err := oro.Open(oro.Config{Connections: map[string]oro.ConnectionConfig{"default": {Driver: sqlite.Open(":memory:")}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close(ctx) })
	if err := db.Register(Models()...); err != nil {
		t.Fatal(err)
	}
	if err := db.Sync(ctx); err != nil {
		t.Fatal(err)
	}

	store := &Store{DB: db}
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

	checkpoints := &Checkpoints{DB: db}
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
