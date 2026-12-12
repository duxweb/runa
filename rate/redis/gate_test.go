package redis

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/duxweb/runa/rate"
	goredis "github.com/redis/go-redis/v9"
)

func TestGateSharesPermitsAcrossInstances(t *testing.T) {
	server := miniredis.RunT(t)
	client := func() *goredis.Client {
		c := goredis.NewClient(&goredis.Options{Addr: server.Addr()})
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	first, second := client(), client()
	ctx := t.Context()
	for _, c := range []*goredis.Client{first, second} {
		registry := rate.New()
		registry.RegisterDriver("redis", Driver(c))
		registry.Rate("shared", rate.Use("redis"))
		result, err := registry.AllowMinute(ctx, "shared", 1, time.Unix(120, 0), "tenant")
		if err != nil || result.Allowed != (c == first) {
			t.Fatal(result, err)
		}
	}
	a, _ := NewGate(first, "test:", time.Second)
	b, _ := NewGate(second, "test:", time.Second)
	var wg sync.WaitGroup
	permits := make(chan rate.Permit, 16)
	for i := range 16 {
		wg.Go(func() {
			p, ok, err := []rate.Gate{a, b}[i%2].TryAcquire(ctx, "shared", 2)
			if err != nil {
				t.Error(err)
			}
			if ok {
				permits <- p
			}
		})
	}
	wg.Wait()
	if len(permits) != 2 {
		t.Fatalf("permits=%d", len(permits))
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if _, err := b.Acquire(wait, "shared", 1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	for range 2 {
		p := <-permits
		if err := p.Release(); err != nil {
			t.Fatal(err)
		}
		if err := p.Release(); err != nil {
			t.Fatal(err)
		}
	}
	if server.Exists("test:shared") {
		t.Fatal("retained empty key")
	}
}

func TestGateExpiredOwnerCannotRenewOrReleaseReplacement(t *testing.T) {
	server := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: server.Addr()})
	defer client.Close()
	g, err := NewGate(client, "test:", 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	old, ok, err := g.TryAcquire(ctx, "key", 1)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	server.FastForward(time.Second)
	current, ok, err := g.TryAcquire(ctx, "key", 1)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	defer current.Release()
	select {
	case <-old.Context().Done():
	case <-time.After(2 * time.Second):
		t.Fatal("expired permit remained active")
	}
	if err := old.Release(); err == nil {
		t.Fatal("missing renewal error")
	}
	if _, ok, err := g.TryAcquire(ctx, "key", 1); ok || err != nil {
		t.Fatal(ok, err)
	}
}
