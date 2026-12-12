package redis

import (
	"context"
	"errors"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/lock"
	goredis "github.com/redis/go-redis/v9"
)

// Driver creates a Redis-backed distributed lock driver.
func Driver(client *goredis.Client, options ...lock.DriverOption) lock.Driver {
	opts := lock.DriverOptions{Name: "redis", Prefix: lock.DefaultRedisPrefix}
	for _, option := range options {
		if option != nil {
			option.ApplyDriver(&opts)
		}
	}
	if opts.Prefix == "" {
		opts.Prefix = lock.DefaultRedisPrefix
	}
	return &redisStore{client: client, options: opts}
}

func newStore(client *goredis.Client, opts options, ownsClient bool) lock.Driver {
	return &redisStore{
		client:     client,
		options:    lock.DriverOptions{Name: opts.driverName, Prefix: opts.prefix},
		ownsClient: ownsClient,
	}
}

type redisStore struct {
	client     *goredis.Client
	options    lock.DriverOptions
	ownsClient bool
}

func (store *redisStore) Name() string {
	if store.options.Name != "" {
		return store.options.Name
	}
	return "redis"
}

// Allocate the fencing number before publishing the lease in the same
// Redis operation. A stalled client cannot acquire a newer fence after expiry.
var acquireScript = goredis.NewScript(`
if redis.call('EXISTS', KEYS[1]) ~= 0 then return '0' end
if redis.call('INCR', KEYS[2]) <= 0 then return redis.error_reply('invalid lock fence') end
redis.call('SET', KEYS[1], ARGV[1], 'PX', ARGV[2])
return redis.call('GET', KEYS[2])
`)

func (store *redisStore) Try(ctx context.Context, key string, token string, ttl time.Duration) (lock.State, bool, error) {
	ctx = core.NormalizeContext(ctx)
	redisKey := store.key(key)
	if ttl <= 0 {
		return lock.State{}, false, errors.New("lock: positive TTL required")
	}
	started := core.Now()
	fencing, err := acquireScript.Run(ctx, store.client, []string{redisKey, redisKey + ":fencing"}, token, max(1, ttl.Milliseconds())).Int64()
	if err != nil || fencing == 0 {
		return lock.State{}, false, err
	}
	return lock.State{
		Key:       key,
		Token:     token,
		Fencing:   uint64(fencing),
		ExpiresAt: started.Add(ttl),
	}, true, nil
}

func (store *redisStore) Renew(ctx context.Context, key string, token string, ttl time.Duration) error {
	ctx = core.NormalizeContext(ctx)
	if ttl <= 0 {
		return errors.New("lock: positive TTL required")
	}
	result, err := store.client.Eval(ctx, renewScript, []string{store.key(key)}, token, max(1, ttl.Milliseconds())).Int()
	if err != nil {
		return err
	}
	if result == 0 {
		return lock.ErrNotHeld
	}
	return nil
}

func (store *redisStore) Release(ctx context.Context, key string, token string) error {
	ctx = core.NormalizeContext(ctx)
	result, err := store.client.Eval(ctx, releaseScript, []string{store.key(key)}, token).Int()
	if err != nil {
		return err
	}
	if result == 0 {
		return lock.ErrNotHeld
	}
	return nil
}

func (store *redisStore) Close(context.Context) error {
	if store.client == nil || !store.ownsClient {
		return nil
	}
	return store.client.Close()
}

func (store *redisStore) key(key string) string { return store.options.Prefix + key }

const releaseScript = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`

const renewScript = `
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("PEXPIRE", KEYS[1], ARGV[2])
end
return 0
`
