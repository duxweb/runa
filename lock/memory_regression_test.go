package lock

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestMemoryDriverPrunesExpiredLocks(t *testing.T) {
	store := MemoryDriver().(*memoryStore)
	ctx := context.Background()
	for i := 0; i < 1279; i++ {
		if _, ok, err := store.Try(ctx, fmt.Sprintf("k-%d", i), "tok", time.Nanosecond); err != nil || !ok {
			t.Fatalf("try %d: ok=%v err=%v", i, ok, err)
		}
	}
	time.Sleep(time.Millisecond)
	// Op #1280 triggers prune (1280 % 256 == 0).
	if _, ok, err := store.Try(ctx, "final", "tok", time.Minute); err != nil || !ok {
		t.Fatalf("final try: ok=%v err=%v", ok, err)
	}
	store.mu.Lock()
	remaining := len(store.locks)
	store.mu.Unlock()
	if remaining > 10 {
		t.Fatalf("expected expired locks to be pruned, remaining=%d", remaining)
	}
}
