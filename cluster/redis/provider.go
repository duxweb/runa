package redis

import (
	"github.com/duxweb/runa/cluster"
	"github.com/duxweb/runa/config"
	runaprovider "github.com/duxweb/runa/provider"
	goredis "github.com/redis/go-redis/v9"
)

type provider struct {
	runaprovider.Base
	items []Option
}

// Provider registers a Redis cluster driver. It can use an injected client,
// explicit connection options, cluster.redis config, redis shared config, or defaults.
func Provider(items ...Option) runaprovider.Provider {
	return &provider{items: append([]Option(nil), items...)}
}

func (provider *provider) Name() string { return "cluster.redis" }

func (provider *provider) Priority() int { return -10 }

func (provider *provider) Register(ctx runaprovider.Context) error {
	registry, err := runaprovider.Invoke[*cluster.DriverRegistry](ctx)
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
	driver := newDriver(client, opts, ownsClient)
	registry.Register(driver)
	return nil
}

func (provider *provider) resolve(ctx runaprovider.Context) (redisOptions, error) {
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

func newClient(opts redisOptions) *goredis.Client {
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
