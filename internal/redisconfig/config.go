// Package redisconfig shares connection settings between optional Redis drivers
// without introducing a Redis client dependency in the runtime.
package redisconfig

import (
	"time"

	"github.com/duxweb/runa/config"
)

const DefaultAddr = "127.0.0.1:6379"

// Connection contains only settings shared between drivers. Key namespaces,
// TTLs and subscriptions are local to each provider.
type Connection struct {
	Addr         string        `toml:"addr"`
	Username     string        `toml:"username"`
	Password     string        `toml:"password"`
	DB           int           `toml:"db"`
	DialTimeout  time.Duration `toml:"dial_timeout"`
	ReadTimeout  time.Duration `toml:"read_timeout"`
	WriteTimeout time.Duration `toml:"write_timeout"`
	PoolSize     int           `toml:"pool_size"`
	MinIdle      int           `toml:"min_idle"`
}

// Bind overlays the named connection and then the provider settings onto
// defaults. Store.Bind preserves omitted fields and honors explicit zeroes.
func (connection *Connection) Bind(store *config.Store, name, path string, local any) error {
	if store == nil {
		return nil
	}
	shared := "redis"
	if name != "" && name != "default" {
		shared += "." + name
	}
	if err := store.Bind(shared, connection); err != nil {
		return err
	}
	if path == "" {
		return nil
	}
	if err := store.Bind(path, connection); err != nil {
		return err
	}
	return store.Bind(path, local)
}
