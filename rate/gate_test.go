package rate

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGateContentionShrinkAndCleanup(t *testing.T) {
	g := NewGate()
	ctx := t.Context()
	var success atomic.Int32
	var wg sync.WaitGroup
	permits := make(chan Permit, 64)
	for range 64 {
		wg.Go(func() {
			p, ok, err := g.TryAcquire(ctx, "shared", 2)
			if err != nil {
				t.Error(err)
			}
			if ok {
				success.Add(1)
				permits <- p
			}
		})
	}
	wg.Wait()
	if success.Load() != 2 {
		t.Fatalf("accepted=%d", success.Load())
	}
	a, b := <-permits, <-permits
	other, ok, err := g.TryAcquire(ctx, "other", 1)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	for range 8 {
		wg.Go(func() { _ = a.Release() })
	}
	wg.Wait()
	if _, ok, err := g.TryAcquire(ctx, "shared", 1); err != nil || ok {
		t.Fatal("shrink did not block new work")
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := g.Acquire(wait, "shared", 1); err != context.DeadlineExceeded {
		t.Fatalf("wait=%v", err)
	}
	wg.Go(func() { _ = b.Release() })
	next, err := g.Acquire(ctx, "shared", 1)
	if err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	_ = next.Release()
	_ = other.Release()
	if a.Context().Err() == nil || len(g.(*localGate).keys) != 0 {
		t.Fatal("active key or context after release")
	}
	if _, _, err := g.TryAcquire(ctx, "shared", 0); err == nil {
		t.Fatal("accepted zero limit")
	}
}

func TestTransientRuleAndMinuteBoundary(t *testing.T) {
	r := New()
	n := len(r.Info())
	ctx := t.Context()
	now := time.Date(2026, 1, 2, 12, 34, 59, 500000000, time.FixedZone("local", 3600))
	for i := range 2 {
		got, err := r.AllowMinute(ctx, "dynamic", 1, now, "caller")
		if err != nil || got.Allowed != (i == 0) || got.RetryAfter != time.Duration(i)*500*time.Millisecond || !got.ResetAt.Equal(now.Add(500*time.Millisecond)) {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	}
	if got, err := r.AllowMinute(ctx, "dynamic", 1, now.Add(time.Second), "caller"); err != nil || !got.Allowed {
		t.Fatal(got, err)
	}
	if _, err := r.AllowMinute(ctx, "dynamic", 0, now); err == nil {
		t.Fatal("accepted zero limit")
	}
	if len(r.Info()) != n {
		t.Fatal("retained transient rule")
	}
	r.Rate("missing", Use("offline"))
	if _, err := r.AllowMinute(ctx, "missing", 1, now); err == nil {
		t.Fatal("ignored registered driver")
	}
}
