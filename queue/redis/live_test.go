package redis

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/duxweb/runa/queue"
	goredis "github.com/redis/go-redis/v9"
)

func TestLiveRedisQueue(t *testing.T) {
	socket := os.Getenv("RUNA_REDIS_TEST_SOCKET")
	if socket == "" {
		t.Skip("run scripts/verify-reliability.sh with redis-server installed")
	}
	client := func() *goredis.Client {
		c := goredis.NewClient(&goredis.Options{Network: "unix", Addr: socket})
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	first, second := client(), client()
	prefix := "test:" + rand.Text() + ":"
	ctx := t.Context()
	a, b := Driver(first, Prefix(prefix)), Driver(second, Prefix(prefix))
	var wg sync.WaitGroup
	ids := make(chan string, 24)
	for i := range 24 {
		wg.Go(func() {
			id, err := []queue.Driver{a, b}[i%2].Push(ctx, "q", &queue.JobMessage{Name: "work", Unique: "shared"})
			if err != nil {
				t.Error(err)
			}
			ids <- id
		})
	}
	wg.Wait()
	close(ids)
	id := <-ids
	for other := range ids {
		if other != id {
			t.Fatal("duplicate job IDs")
		}
	}
	claim, err := a.Reserve(ctx, "q", 2, 20*time.Millisecond)
	if err != nil || len(claim) != 1 {
		t.Fatalf("first claim: %v %v", claim, err)
	}
	if _, err := b.Push(ctx, "q", &queue.JobMessage{ID: id, Name: "replacement"}); err == nil {
		t.Fatal("overwrote a reserved job")
	}
	time.Sleep(45 * time.Millisecond)
	if !errors.Is(a.Renew(claim[0].ReservationContext(ctx), "q", id, time.Minute), queue.ErrStaleReservation) {
		t.Fatal("revived an expired claim before redelivery")
	}
	retry, err := b.Reserve(ctx, "q", 1, time.Minute)
	if err != nil || len(retry) != 1 || retry[0].Attempt != 2 {
		t.Fatalf("redelivery: %v %v", retry, err)
	}
	stale := claim[0].ReservationContext(ctx)
	if !errors.Is(a.Ack(stale, "q", id), queue.ErrStaleReservation) || !errors.Is(a.Renew(stale, "q", id, time.Minute), queue.ErrStaleReservation) {
		t.Fatal("stale reservation accepted")
	}
	current := retry[0].ReservationContext(ctx)
	if err := b.Ack(current, "q", id); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(b.Renew(current, "q", id, time.Minute), queue.ErrStaleReservation) {
		t.Fatal("removed reservation renewed")
	}
	if next, err := a.Push(ctx, "q", &queue.JobMessage{Name: "work", Unique: "shared"}); err != nil || next == id {
		t.Fatalf("unique key retained: %q, %v", next, err)
	}
}

func TestLiveRedisQueueReconnect(t *testing.T) {
	socket := os.Getenv("RUNA_REDIS_TEST_SOCKET")
	if socket == "" {
		t.Skip("run scripts/verify-reliability.sh with redis-server installed")
	}
	// Drop only our client-side socket. Never disconnect a server-side client
	// by name or address, which could also match another worker.
	sockets := make(chan net.Conn, 1)
	c := goredis.NewClient(&goredis.Options{
		Network: "unix", Addr: socket, PoolSize: 1, MaxActiveConns: 1,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := new(net.Dialer).DialContext(ctx, network, addr)
			if err == nil {
				select {
				case sockets <- conn:
				default:
				}
			}
			return conn, err
		},
	})
	defer c.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	d := Driver(c, Prefix("test:"+rand.Text()+":"))
	id, err := d.Push(ctx, "q", &queue.JobMessage{Name: "work"})
	if err != nil {
		t.Fatal(err)
	}
	claim, err := d.Reserve(ctx, "q", 1, time.Minute)
	if err != nil || len(claim) != 1 || claim[0].ID != id {
		t.Fatalf("reserve: %v %v", claim, err)
	}
	if err := (<-sockets).Close(); err != nil {
		t.Fatal(err)
	}
	current := claim[0].ReservationContext(ctx)
	if err := d.Renew(current, "q", id, time.Minute); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sockets:
	default:
		t.Fatal("connection was not replaced")
	}
	if err := d.Ack(current, "q", id); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(d.Ack(current, "q", id), queue.ErrStaleReservation) {
		t.Fatal("acknowledged reservation twice")
	}
	if jobs, err := d.Reserve(ctx, "q", 1, time.Minute); err != nil || len(jobs) != 0 {
		t.Fatalf("unexpected redelivery: %v %v", jobs, err)
	}
}
