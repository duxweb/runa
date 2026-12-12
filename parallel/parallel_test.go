package parallel

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

func TestMapBoundsAndPartialResults(t *testing.T) {
	fail := errors.New("invalid item")
	first := make(chan struct{})
	second := make(chan struct{})
	var active, peak atomic.Int32
	out, err := Map(t.Context(), 2, []int{1, 2, 3, 4}, func(ctx context.Context, v int) (int, error) {
		n := active.Add(1)
		defer active.Add(-1)
		if n == 2 {
			peak.Store(n)
		}
		if n > 2 {
			t.Errorf("excess workers: %d", n)
		}
		switch v {
		case 1:
			close(first)
			<-second
		case 2:
			<-first
			close(second)
			return 0, fail
		}
		return v * 2, nil
	})
	if err != nil || peak.Load() != 2 || out[0].Value != 2 || out[1].Err != fail || out[2].Value != 6 || out[3].Value != 8 {
		t.Fatalf("map=%v err=%v", out, err)
	}
}

func TestMapCancelMarksSkipped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	out, err := Map(ctx, 1, []int{1, 2, 3}, func(ctx context.Context, i int) (int, error) { cancel(); return i, ctx.Err() })
	if err != context.Canceled || out[0].Err != err || out[1].Err != ErrNotStarted || out[2].Err != ErrNotStarted {
		t.Fatalf("map=%v err=%v", out, err)
	}
}

func TestForEachFirstErrorCancelsAndJoins(t *testing.T) {
	fail := errors.New("stop")
	started := make(chan struct{})
	finished := false
	err := ForEach(t.Context(), 2, []int{1, 2, 3}, func(ctx context.Context, v int) error {
		switch v {
		case 1:
			close(started)
			<-ctx.Done()
			finished = true
			return ctx.Err()
		case 2:
			<-started
			return fail
		default:
			t.Error("started queued item")
			return nil
		}
	})
	if !finished || err != fail {
		t.Fatalf("finished=%v err=%v", finished, err)
	}
}

func TestEmptyBatchAndInvalidLimit(t *testing.T) {
	fn := func(context.Context, int) (int, error) { t.Error("unexpected callback"); return 0, nil }
	if out, err := Map(t.Context(), 10, []int{}, fn); err != nil || len(out) != 0 {
		t.Fatal(out, err)
	}
	if _, err := Map(t.Context(), 0, []int{1}, fn); err == nil {
		t.Fatal("accepted invalid limit")
	}
}
