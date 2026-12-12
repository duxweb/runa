package redis

import (
	"crypto/rand"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/duxweb/runa/rate"
	goredis "github.com/redis/go-redis/v9"
)

func TestLiveRedisRate(t *testing.T) {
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
	a, b := Driver(first, rate.Prefix(prefix)), Driver(second, rate.Prefix(prefix))
	for _, alg := range []rate.Algorithm{rate.AlgorithmSlidingWindow, rate.AlgorithmFixedWindow, rate.AlgorithmTokenBucket} {
		rule := rate.Rule{Algorithm: alg, Limit: 7, Burst: 7, Window: time.Minute}
		allowed := make(chan struct{}, 40)
		var wg sync.WaitGroup
		for i := range 40 {
			wg.Go(func() {
				res, err := []rate.Driver{a, b}[i%2].Allow(ctx, rule, string(alg))
				if err != nil {
					t.Error(err)
				}
				if res.Allowed {
					allowed <- struct{}{}
				}
			})
		}
		wg.Wait()
		if len(allowed) != 7 {
			t.Fatalf("algorithm %v admitted %d", alg, len(allowed))
		}
	}
	rule := rate.Rule{Algorithm: rate.AlgorithmTokenBucket, Limit: 1, Burst: 4, Window: time.Minute}
	for range 4 {
		if _, err := a.Allow(ctx, rule, "burst"); err != nil {
			t.Fatal(err)
		}
	}
	if ttl := first.PTTL(ctx, prefix+"burst").Val(); ttl < 3*time.Minute {
		t.Fatalf("bucket expires before a complete refill: %s", ttl)
	}
	one, _ := NewGate(first, prefix, 300*time.Millisecond)
	two, _ := NewGate(second, prefix, 300*time.Millisecond)
	p, err := one.Acquire(ctx, "slots", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Release()
	time.Sleep(400 * time.Millisecond)
	if other, ok, err := two.TryAcquire(ctx, "slots", 1); err != nil || ok {
		if ok {
			_ = other.Release()
		}
		t.Fatalf("permit not renewed: %v", err)
	}
	if err := first.Del(ctx, prefix+"slots").Err(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.Context().Done():
	case <-time.After(2 * time.Second):
		t.Fatal("missing permit did not cancel work")
	}
	if err := p.Release(); err == nil {
		t.Fatal("lost permit reported success")
	}
}
