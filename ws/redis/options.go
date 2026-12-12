package redis

import (
	"time"

	"github.com/duxweb/runa/internal/redisconfig"
	goredis "github.com/redis/go-redis/v9"
)

// Option configures Redis websocket broker/presence provider.
type Option func(*options)

type options struct {
	configPath string
	useName    string
	client     *goredis.Client
	redisconfig.Connection
	hubs           []string
	channel        string
	presencePrefix string
}

func Client(client *goredis.Client) Option { return func(options *options) { options.client = client } }
func Addr(value string) Option             { return func(options *options) { options.Addr = value } }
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
func Hubs(names ...string) Option {
	return func(options *options) { options.hubs = append([]string(nil), names...) }
}
func Channel(value string) Option { return func(options *options) { options.channel = value } }
func PresencePrefix(value string) Option {
	return func(options *options) { options.presencePrefix = value }
}
