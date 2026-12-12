package redis

import (
	"context"

	"github.com/duxweb/runa/config"
	"github.com/duxweb/runa/internal/redisconfig"
	runaprovider "github.com/duxweb/runa/provider"
	"github.com/duxweb/runa/ws"
	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultSharedName = "default"
	defaultConfigPath = "ws.redis"
)

type provider struct {
	runaprovider.Base
	items      []Option
	client     *goredis.Client
	ownsClient bool
}

// Provider configures websocket hubs with Redis broker and presence. It can use
// an injected client, explicit connection options, ws.redis config, redis shared
// config, or defaults.
func Provider(items ...Option) runaprovider.Provider {
	return &provider{items: append([]Option(nil), items...)}
}

func (provider *provider) Name() string { return "ws.redis" }

func (provider *provider) Priority() int { return 10 }

func (provider *provider) Register(ctx runaprovider.Context) error {
	registry, err := runaprovider.Invoke[*ws.Registry](ctx)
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
	provider.client = client
	provider.ownsClient = ownsClient
	selected := hubSet(opts.hubs)
	for _, hub := range registry.Hubs() {
		if hub == nil || (len(selected) > 0 && !selected[hub.Name()]) {
			continue
		}
		hub.Configure(ws.Config{
			Broker:   Broker(client, opts.channel),
			Presence: Presence(client, opts.presencePrefix),
		})
	}
	return nil
}

func (provider *provider) Shutdown(ctx context.Context, _ runaprovider.Context) error {
	if provider.client == nil || !provider.ownsClient {
		return nil
	}
	return provider.client.Close()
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
	if len(item.Hubs) > 0 {
		opts.hubs = append([]string(nil), item.Hubs...)
	}
	if item.Channel != nil {
		opts.channel = *item.Channel
	}
	if item.PresencePrefix != nil {
		opts.presencePrefix = *item.PresencePrefix
	}
	applyOptions(&opts, provider.items...)
	normalizeOptions(&opts)
	return opts, nil
}

type redisConfig struct {
	Hubs           []string `toml:"hubs"`
	Channel        *string  `toml:"channel"`
	PresencePrefix *string  `toml:"presence_prefix"`
}

func defaultOptions() options {
	return options{useName: defaultSharedName, Connection: redisconfig.Connection{Addr: redisconfig.DefaultAddr}, channel: defaultChannel, presencePrefix: defaultPresencePrefix}
}

func applyOptions(opts *options, items ...Option) {
	for _, item := range items {
		if item != nil {
			item(opts)
		}
	}
}

func normalizeOptions(opts *options) {
	if opts.useName == "" {
		opts.useName = defaultSharedName
	}
	if opts.Addr == "" {
		opts.Addr = redisconfig.DefaultAddr
	}
	if opts.channel == "" {
		opts.channel = defaultChannel
	}
	if opts.presencePrefix == "" {
		opts.presencePrefix = defaultPresencePrefix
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

func hubSet(names []string) map[string]bool {
	if len(names) == 0 {
		return nil
	}
	items := make(map[string]bool, len(names))
	for _, name := range names {
		if name != "" {
			items[name] = true
		}
	}
	return items
}

var _ runaprovider.Provider = (*provider)(nil)
