package lock

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTryWithBusyAndPanicCleanup(t *testing.T) {
	l := New().MustOf(DefaultName)
	ctx := t.Context()
	var work context.Context
	func() {
		defer func() {
			if recover() != "test" {
				t.Fatal("callback panic did not propagate")
			}
		}()
		_, _ = TryWith(ctx, l, "job", func(c context.Context) error {
			work = c
			ok, err := TryWith(ctx, l, "job", func(context.Context) error { t.Error("unexpected callback"); return nil })
			if err != nil || ok {
				t.Errorf("busy: acquired=%v err=%v", ok, err)
			}
			panic("test")
		}, AutoRenew(true))
	}()
	if work == nil || work.Err() == nil {
		t.Fatal("callback context still active")
	}
	if ok, err := TryWith(ctx, l, "job", func(context.Context) error { return nil }); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

type lostDriver struct{ Driver }

func (d lostDriver) Renew(context.Context, string, string, time.Duration) error { return ErrNotHeld }

func TestTryWithLeaseLossCancelsWork(t *testing.T) {
	l := newLocker("test", lostDriver{MemoryDriver()}, Options{TTL: 90 * time.Millisecond, AutoRenew: true})
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	ok, err := TryWith(ctx, l, "job", func(c context.Context) error {
		<-c.Done()
		if !errors.Is(context.Cause(c), ErrNotHeld) {
			t.Errorf("cause=%v", context.Cause(c))
		}
		return c.Err()
	})
	if !ok || !errors.Is(err, ErrNotHeld) {
		t.Fatal(ok, err)
	}
}
