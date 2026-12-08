package ws

import (
	"context"
	"testing"
	"time"
)

func TestHubRegisterAfterStopClosesClient(t *testing.T) {
	hub := New("test", Config{})
	if err := hub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	if err := hub.Stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}

	client := newClient(hub, nil, Identity{ID: "late-1", Name: "late"}, "127.0.0.1", "test")
	if hub.register(client) {
		t.Fatalf("expected register on closed hub to return false")
	}
	if !client.closed.Load() {
		t.Fatalf("expected late client to be marked closed")
	}
	if _, ok := hub.Client("late-1"); ok {
		t.Fatalf("late client should not be present in hub.clients")
	}
	if clients := hub.Clients(); len(clients) != 0 {
		t.Fatalf("expected no presence entries after closed register, got %d", len(clients))
	}
}

func TestClosedClientSubscribeAndTouchDoNotWriteGhosts(t *testing.T) {
	hub := New("test", Config{PingInterval: 30 * time.Millisecond})
	if err := hub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer hub.Stop(context.Background())

	client := newClient(hub, nil, Identity{ID: "c-1", Name: "alice"}, "127.0.0.1", "test")
	if !hub.register(client) {
		t.Fatalf("register failed")
	}
	if err := client.Close(CloseReason("normal")); err != nil {
		t.Fatalf("close: %v", err)
	}

	if err := client.Subscribe("ghost-room"); err == nil {
		t.Fatalf("expected subscribe on closed client to fail")
	}
	hub.mu.RLock()
	_, hasGhost := hub.channels["ghost-room"]
	hub.mu.RUnlock()
	if hasGhost {
		t.Fatalf("closed client wrote ghost channel entry")
	}

	// Force lastPresence far in the past and invoke touch; closed client must not re-insert presence.
	client.mu.Lock()
	client.lastPresence = time.Now().Add(-time.Hour)
	client.mu.Unlock()
	client.touch()

	if clients := hub.Clients(); len(clients) != 0 {
		t.Fatalf("closed client touch wrote ghost presence entry: %+v", clients)
	}
}

func TestSlowClientBroadcastKicksAsyncWithoutBlocking(t *testing.T) {
	hub := New("test", Config{SendBuffer: 1})
	if err := hub.Start(context.Background()); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer hub.Stop(context.Background())

	slow := newClient(hub, nil, Identity{ID: "slow", Name: "slow"}, "127.0.0.1", "test")
	fast := newClient(hub, nil, Identity{ID: "fast", Name: "fast"}, "127.0.0.1", "test")
	hub.register(slow)
	hub.register(fast)

	// Fill slow client's send buffer so next broadcast triggers async kick.
	slow.send <- []byte(`{"fill":true}`)

	done := make(chan error, 1)
	go func() {
		done <- hub.Broadcast("ping", map[string]string{"k": "v"})
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("broadcast blocked on slow client")
	}

	// Fast client must still receive the broadcast payload.
	select {
	case <-fast.send:
	case <-time.After(time.Second):
		t.Fatalf("fast client did not receive broadcast")
	}

	// Slow client must be closed asynchronously.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if slow.closed.Load() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("slow client was not closed asynchronously")
}
