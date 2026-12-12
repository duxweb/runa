package redis

import (
	"time"

	"github.com/duxweb/runa/internal/redisconfig"
	goredis "github.com/redis/go-redis/v9"
)

type Option func(*options)

type options struct {
	prefix     string
	driverName string
	configPath string
	useName    string
	client     *goredis.Client
	redisconfig.Connection
}

func defaultOptions() options {
	return options{prefix: "runa:message:", driverName: defaultDriverName, useName: defaultSharedName, Connection: redisconfig.Connection{Addr: redisconfig.DefaultAddr}}
}

func Prefix(value string) Option {
	return func(options *options) {
		options.prefix = value
	}
}

// Client uses an existing Redis client. The driver will not close injected clients.
func Client(client *goredis.Client) Option { return func(options *options) { options.client = client } }

func Addr(value string) Option { return func(options *options) { options.Addr = value } }
func Auth(username string, password string) Option {
	return func(options *options) { options.Username, options.Password = username, password }
}
func Password(value string) Option { return func(options *options) { options.Password = value } }
func DB(value int) Option          { return func(options *options) { options.DB = value } }
func DialTimeout(value time.Duration) Option {
	return func(options *options) { options.DialTimeout = value }
}
func ReadTimeout(value time.Duration) Option {
	return func(options *options) { options.ReadTimeout = value }
}
func WriteTimeout(value time.Duration) Option {
	return func(options *options) { options.WriteTimeout = value }
}
func PoolSize(value int) Option { return func(options *options) { options.PoolSize = value } }
func MinIdle(value int) Option  { return func(options *options) { options.MinIdle = value } }
func Config(path string) Option { return func(options *options) { options.configPath = path } }
func Use(name string) Option    { return func(options *options) { options.useName = name } }
func Name(value string) Option  { return func(options *options) { options.driverName = value } }
