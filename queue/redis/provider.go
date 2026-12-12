package redis

import (
	"context"

	"github.com/duxweb/runa/config"
	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/internal/redisconfig"
	runaprovider "github.com/duxweb/runa/provider"
	"github.com/duxweb/runa/queue"
	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultDriverName = "redis"
	defaultSharedName = "default"
	defaultConfigPath = "queue.redis"
)

type provider struct {
	runaprovider.Base
	items []Option
}

// Provider registers a Redis queue driver. It can use an injected client,
// explicit connection options, queue.redis config, redis shared config, or defaults.
func Provider(items ...Option) runaprovider.Provider {
	return &provider{items: append([]Option(nil), items...)}
}

func (provider *provider) Name() string { return "queue.redis" }

func (provider *provider) Priority() int { return 10 }

func (provider *provider) Register(ctx runaprovider.Context) error {
	registry, err := runaprovider.Invoke[*queue.Registry](ctx)
	if err != nil {
		return err
	}
	opts, err := provider.resolve(ctx)
	if err != nil {
		return err
	}
	client := opts.client
	ownsClient := false
	if client == nil {
		client = newClient(opts)
		ownsClient = true
	}
	registry.RegisterDriver(opts.driverName, &driver{client: client, options: opts, ownsClient: ownsClient})
	return nil
}

func (provider *provider) resolve(ctx runaprovider.Context) (options, error) {
	opts := defaultOptions()
	selector := opts
	applyOptions(&selector, provider.items...)
	store, _ := runaprovider.Invoke[*config.Store](ctx)
	path := selector.configPath
	if path == "" {
		path = defaultConfigPath
	}
	var item redisConfig
	if err := opts.Bind(store, selector.useName, path, &item); err != nil {
		return opts, err
	}
	if item.Prefix != nil {
		opts.prefix = *item.Prefix
	}
	applyOptions(&opts, provider.items...)
	normalizeOptions(&opts)
	return opts, nil
}

type redisConfig struct {
	Prefix *string `toml:"prefix"`
}

func defaultOptions() options {
	return options{
		prefix:     "runa:queue",
		driverName: defaultDriverName,
		useName:    defaultSharedName,
		Connection: redisconfig.Connection{Addr: redisconfig.DefaultAddr},
		now:        core.Now,
	}
}

func applyOptions(opts *options, items ...Option) {
	for _, item := range items {
		if item != nil {
			item(opts)
		}
	}
}

func normalizeOptions(opts *options) {
	if opts.driverName == "" {
		opts.driverName = defaultDriverName
	}
	if opts.useName == "" {
		opts.useName = defaultSharedName
	}
	if opts.Addr == "" {
		opts.Addr = redisconfig.DefaultAddr
	}
	if opts.prefix == "" {
		opts.prefix = "runa:queue"
	}
	if opts.now == nil {
		opts.now = core.Now
	}
}

func newClient(opts options) *goredis.Client {
	return goredis.NewClient(&goredis.Options{
		Addr:         opts.Addr,
		Username:     opts.Username,
		Password:     opts.Password,
		DB:           opts.DB,
		DialTimeout:  opts.DialTimeout,
		ReadTimeout:  opts.ReadTimeout,
		WriteTimeout: opts.WriteTimeout,
		PoolSize:     opts.PoolSize,
		MinIdleConns: opts.MinIdle,
	})
}

var _ runaprovider.Provider = (*provider)(nil)

func (provider *provider) Shutdown(context.Context, runaprovider.Context) error { return nil }
