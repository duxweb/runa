package amqp

import (
	"fmt"
	"time"

	"github.com/duxweb/runa/config"
	runaprovider "github.com/duxweb/runa/provider"
	"github.com/duxweb/runa/queue"
	amqp091 "github.com/rabbitmq/amqp091-go"
)

const (
	defaultConfirmTimeout = 10 * time.Second
	defaultDriverName     = "amqp"
	defaultSharedName     = "default"
	defaultConfigPath     = "queue.amqp"
	defaultAMQPURL        = "amqp://guest:guest@127.0.0.1:5672/"
)

type provider struct {
	runaprovider.Base
	items []Option
}

func Provider(items ...Option) runaprovider.Provider {
	return &provider{items: append([]Option(nil), items...)}
}
func (provider *provider) Name() string  { return "queue.amqp" }
func (provider *provider) Priority() int { return 10 }

func (provider *provider) Register(ctx runaprovider.Context) error {
	registry, err := runaprovider.Invoke[*queue.Registry](ctx)
	if err != nil {
		return err
	}
	opts := provider.resolve(ctx)
	conn := opts.conn
	ownsConn := false
	if conn == nil {
		conn, err = opts.dial()
		if err != nil {
			return err
		}
		ownsConn = true
	}
	driver := newDriver(conn, opts, ownsConn)
	registry.RegisterDriver(opts.driverName, driver)
	return nil
}

func (opts options) dial() (*amqp091.Connection, error) {
	if opts.failover == nil {
		return amqp091.Dial(opts.url)
	}
	endpoints := append([]string{opts.url}, opts.failover.urls...)
	timeout := min(3*time.Second, opts.confirmTimeout/time.Duration(len(endpoints)))
	if timeout <= 0 {
		return nil, fmt.Errorf("amqp: insufficient failover timeout")
	}
	budgets := make([]time.Duration, len(endpoints))
	var first amqp091.URI
	for i, endpoint := range endpoints {
		uri, err := amqp091.ParseURI(endpoint)
		if err != nil || endpoint == "" {
			return nil, fmt.Errorf("amqp: invalid endpoint %d", i+1)
		}
		if i == 0 {
			first = uri
		} else if uri.Vhost != first.Vhost || uri.Scheme != first.Scheme {
			return nil, fmt.Errorf("amqp: endpoint %d must use the primary scheme and virtual host", i+1)
		}
		budgets[i] = timeout
		if uri.ConnectionTimeout > 0 && uri.ConnectionTimeout < int(timeout/time.Millisecond) {
			budgets[i] = time.Duration(uri.ConnectionTimeout) * time.Millisecond
		}
	}
	var lastErr error
	for i, endpoint := range endpoints {
		conn, err := amqp091.DialConfig(endpoint, amqp091.Config{Dial: amqp091.DefaultDial(budgets[i])})
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("amqp: failed to connect to %d endpoints: %w", len(endpoints), lastErr)
}

func (provider *provider) resolve(ctx runaprovider.Context) options {
	opts := defaultOptions()
	selector := opts
	applyOptions(&selector, provider.items...)
	store, _ := runaprovider.Invoke[*config.Store](ctx)
	if store != nil {
		applyAMQPConfig(&opts, readAMQPConfig(store, sharedAMQPPath(selector.useName)))
		path := selector.configPath
		if path == "" {
			path = defaultConfigPath
		}
		applyAMQPConfig(&opts, readAMQPConfig(store, path))
	}
	applyOptions(&opts, provider.items...)
	normalizeOptions(&opts)
	return opts
}

type amqpConfig struct {
	Quorum         *bool          `toml:"quorum"`
	Failover       []string       `toml:"failover"`
	URL            *string        `toml:"url"`
	Exchange       *string        `toml:"exchange"`
	Prefix         *string        `toml:"prefix"`
	Prefetch       *int           `toml:"prefetch"`
	ConfirmTimeout *time.Duration `toml:"confirm_timeout"`
}

func defaultOptions() options {
	return options{prefetch: 1, confirmTimeout: defaultConfirmTimeout, driverName: defaultDriverName, useName: defaultSharedName, url: defaultAMQPURL}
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
	if opts.url == "" {
		opts.url = defaultAMQPURL
	}
	if opts.confirmTimeout <= 0 {
		opts.confirmTimeout = defaultConfirmTimeout
	}
	if opts.prefetch <= 0 {
		opts.prefetch = 1
	}
}

func readAMQPConfig(store *config.Store, path string) amqpConfig {
	var item amqpConfig
	if store == nil || path == "" || !store.Has(path) {
		return item
	}
	_ = store.Bind(path, &item)
	return item
}

func applyAMQPConfig(opts *options, item amqpConfig) {
	if item.Quorum != nil {
		opts.quorum = *item.Quorum
	}
	if item.Failover != nil {
		Failover(item.Failover...)(opts)
	}
	if item.URL != nil {
		opts.url = *item.URL
	}
	if item.Exchange != nil {
		opts.exchange = *item.Exchange
	}
	if item.Prefix != nil {
		opts.prefix = *item.Prefix
	}
	if item.ConfirmTimeout != nil {
		opts.confirmTimeout = *item.ConfirmTimeout
	}
	if item.Prefetch != nil {
		opts.prefetch = *item.Prefetch
	}
}

func sharedAMQPPath(name string) string {
	if name == "" || name == defaultSharedName {
		return "amqp"
	}
	return "amqp." + name
}

var _ runaprovider.Provider = (*provider)(nil)
