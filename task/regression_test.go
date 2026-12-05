package task

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDispatchMessageCanceledDuringDelayDoesNotDeadlock(t *testing.T) {
	reg := New()
	reg.Register("noop", func(ctx context.Context, t *TaskOf[struct{}]) error { return nil })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := reg.DispatchMessage(ctx, Message{
		Name:    "noop",
		Payload: []byte(`{}`),
		Delay:   time.Hour,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
