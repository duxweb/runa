package session

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestMemoryStoreEnforcesOwnershipAndKeepsNativeMessages(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	if err := store.Create(ctx, Session{ID: "s-1", OwnerID: "u-1", Model: "openai/gpt"}); err != nil {
		t.Fatal(err)
	}
	message := schema.UserMessage("hello")
	if err := store.Append(ctx, "u-1", "s-1", message); err != nil {
		t.Fatal(err)
	}
	message.Content = "changed"
	history, err := store.History(ctx, "u-1", "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Value.Content != "hello" {
		t.Fatalf("history = %#v", history)
	}
	if _, err := store.Get(ctx, "u-2", "s-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner read = %v", err)
	}
}

func TestMemoryCheckpointsCopiesAndDeletesValues(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryCheckpoints()
	value := []byte{1, 2, 3}
	if err := store.Set(ctx, "session-1", value); err != nil {
		t.Fatal(err)
	}
	value[0] = 9
	stored, exists, err := store.Get(ctx, "session-1")
	if err != nil || !exists || stored[0] != 1 {
		t.Fatalf("checkpoint = %v, %v, %v", stored, exists, err)
	}
	stored[1] = 9
	stored, exists, err = store.Get(ctx, "session-1")
	if err != nil || !exists || stored[1] != 2 {
		t.Fatalf("checkpoint was not copied on read: %v, %v, %v", stored, exists, err)
	}
	if err := store.Delete(ctx, "session-1"); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := store.Get(ctx, "session-1"); err != nil || exists {
		t.Fatalf("deleted checkpoint exists = %v, err = %v", exists, err)
	}
}
