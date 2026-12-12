package amqp

import (
	"slices"
	"time"

	amqp091 "github.com/rabbitmq/amqp091-go"
)

// Option configures AMQP queue driver.
type Option func(*options)

type options struct {
	exchange       string
	prefix         string
	prefetch       int
	confirmTimeout time.Duration
	driverName     string
	configPath     string
	useName        string
	conn           *amqp091.Connection
	url            string
	quorum         bool
	failover       *failoverEndpoints
}

// Keep options comparable. The endpoint list is immutable after construction.
type failoverEndpoints struct {
	urls []string
}

// Conn uses an existing AMQP connection. The driver will not close injected connections.
func Conn(conn *amqp091.Connection) Option { return func(options *options) { options.conn = conn } }

// URL sets the AMQP URL used when the driver creates its own connection.
func URL(value string) Option { return func(options *options) { options.url = value } }

// Failover adds alternate URLs for provider-owned connections. All endpoints
// must serve the same virtual host on the same cluster. An empty list clears
// any alternates supplied by configuration or earlier options.
func Failover(urls ...string) Option {
	var endpoints *failoverEndpoints
	if len(urls) > 0 {
		endpoints = &failoverEndpoints{urls: slices.Clone(urls)}
	}
	return func(opts *options) { opts.failover = endpoints }
}

// Quorum declares durable RabbitMQ quorum queues on both publish and consume.
func Quorum() Option { return func(opts *options) { opts.quorum = true } }

func (opts options) queueArgs() amqp091.Table {
	if opts.quorum {
		return amqp091.Table{"x-queue-type": "quorum"}
	}
	return nil
}

// Exchange sets AMQP exchange name.
func Exchange(value string) Option {
	return func(options *options) { options.exchange = value }
}

// Prefix sets queue name prefix.
func Prefix(value string) Option {
	return func(options *options) { options.prefix = value }
}

// Prefetch sets the AMQP channel prefetch count for consumers.
func Prefetch(value int) Option {
	return func(options *options) { options.prefetch = value }
}

// ConfirmTimeout bounds waiting for the publisher channel and broker confirmation.
// The default is ten seconds. An earlier context deadline takes precedence.
func ConfirmTimeout(value time.Duration) Option {
	return func(options *options) { options.confirmTimeout = value }
}

// Config sets the feature-specific config path. Defaults to queue.amqp.
func Config(path string) Option { return func(options *options) { options.configPath = path } }

// Use selects the shared amqp config name used by Provider.
func Use(name string) Option { return func(options *options) { options.useName = name } }

// Name sets the queue driver registration name used by Provider.
func Name(value string) Option { return func(options *options) { options.driverName = value } }
