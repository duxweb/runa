package redis

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/duxweb/runa/internal/lease"
	"github.com/duxweb/runa/rate"
	goredis "github.com/redis/go-redis/v9"
)

type gate struct {
	client *goredis.Client
	prefix string
	ttl    time.Duration
}

// NewGate shares a concurrency budget across clients with the same Redis
// key prefix. The caller owns the client. Permits renew until release or
// cancellation. An abandoned lease expires after ttl.
func NewGate(client *goredis.Client, prefix string, ttl time.Duration) (rate.Gate, error) {
	if client == nil || ttl < time.Millisecond {
		return nil, errors.New("rate: Redis client and TTL of at least one millisecond required")
	}
	if prefix == "" {
		prefix = "runa:gate:"
	}
	return &gate{client: client, prefix: prefix, ttl: ttl.Truncate(time.Millisecond)}, nil
}

// Redis time avoids clock skew between callers. Renewals must find the same
// unexpired token. A shorter lease must not shorten the longest lease's TTL.
var claimScript = goredis.NewScript(redisClock + `
local key, token = KEYS[1], ARGV[1]
local limit, ttl = tonumber(ARGV[2]), tonumber(ARGV[3])
redis.call("ZREMRANGEBYSCORE", key, "-inf", now)
local exists = redis.call("ZSCORE", key, token)
if not exists and (limit == 0 or redis.call("ZCARD", key) >= limit) then
 return 0
end
redis.call("ZADD", key, now+ttl, token)
local last = redis.call("ZREVRANGE", key, 0, 0, "WITHSCORES")
redis.call("PEXPIRE", key, tonumber(last[2])-now)
return 1
`)

func (g *gate) TryAcquire(ctx context.Context, key string, limit int) (rate.Permit, bool, error) {
	if ctx == nil || strings.TrimSpace(key) == "" || limit < 1 {
		return nil, false, errors.New("rate: context, key and positive limit required")
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	keys := []string{g.prefix + key}
	token := rand.Text()
	claim := func(ctx context.Context, n int) (bool, error) {
		count, err := claimScript.Run(ctx, g.client, keys, token, n, g.ttl.Milliseconds()).Int()
		return count == 1, err
	}
	started := time.Now()
	ok, err := claim(ctx, limit)
	if err != nil || !ok {
		return nil, false, err
	}
	work, stop := lease.Maintain(ctx, started, g.ttl, func(ctx context.Context) error {
		ok, err := claim(ctx, 0)
		if err == nil && !ok {
			return errors.New("rate: Redis permit lost")
		}
		return err
	})
	p := &permit{ctx: work, release: sync.OnceValue(func() error {
		failure := stop()
		cleanup, cancel := context.WithTimeout(context.Background(), min(g.ttl, 5*time.Second))
		defer cancel()
		return errors.Join(failure, g.client.ZRem(cleanup, keys[0], token).Err())
	})}
	if work.Err() != nil {
		return nil, false, errors.Join(context.Cause(work), p.Release())
	}
	return p, true, nil
}

func (g *gate) Acquire(ctx context.Context, key string, limit int) (rate.Permit, error) {
	for {
		p, ok, err := g.TryAcquire(ctx, key, limit)
		if ok || err != nil {
			return p, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(50*time.Millisecond, max(time.Millisecond, g.ttl/3))):
		}
	}
}

type permit struct {
	ctx     context.Context
	release func() error
}

func (p *permit) Context() context.Context { return p.ctx }
func (p *permit) Release() error           { return p.release() }
