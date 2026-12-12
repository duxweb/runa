package redis

import (
	"crypto/rand"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/duxweb/runa/lock"
	goredis "github.com/redis/go-redis/v9"
)

func TestLiveRedisLock(t *testing.T) {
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
	a, b := Driver(first, lock.Prefix(prefix)), Driver(second, lock.Prefix(prefix))
	var wg sync.WaitGroup
	winners := make(chan lock.State, 24)
	for i := range 24 {
		wg.Go(func() {
			state, ok, err := []lock.Driver{a, b}[i%2].Try(ctx, "key", rand.Text(), time.Minute)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners <- state
			}
		})
	}
	wg.Wait()
	if len(winners) != 1 {
		t.Fatalf("lock owners=%d", len(winners))
	}
	old := <-winners
	if err := first.PExpire(ctx, prefix+"key", time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	state, ok, err := b.Try(ctx, "key", "new", time.Minute)
	if err != nil || !ok || state.Fencing <= old.Fencing {
		t.Fatalf("new lock: %+v %v", state, err)
	}
	if !errors.Is(a.Renew(ctx, "key", old.Token, time.Minute), lock.ErrNotHeld) || !errors.Is(a.Release(ctx, "key", old.Token), lock.ErrNotHeld) {
		t.Fatal("stale token accepted")
	}
	if err := b.Release(ctx, "key", "new"); err != nil {
		t.Fatal(err)
	}
	if err := first.Set(ctx, prefix+"key:fencing", "bad counter", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := a.Try(ctx, "key", "stale", time.Minute); ok || err == nil {
		t.Fatal("accepted an invalid fencing counter")
	}
	if first.Exists(ctx, prefix+"key").Val() != 0 {
		t.Fatal("failed acquisition stranded a lock")
	}
}
