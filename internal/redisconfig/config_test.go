package redisconfig

import (
	"testing"
	"time"

	"github.com/duxweb/runa/config"
)

func TestConnectionPrecedence(t *testing.T) {
	store := config.New("", nil)
	for path, v := range map[string]any{
		"redis":       map[string]any{"addr": "default", "prefix": "ignored", "custom": map[string]any{"addr": "custom", "db": 3, "password": "secret", "dial_timeout": "3s"}},
		"queue.redis": map[string]any{"db": 0, "password": "", "prefix": "own"},
	} {
		if err := store.Set(path, v); err != nil {
			t.Fatal(err)
		}
	}
	var local struct {
		Prefix string `toml:"prefix"`
	}
	first := Connection{PoolSize: 10}
	if err := first.Bind(store, "default", "cache.redis", &local); err != nil {
		t.Fatal(err)
	}
	if first.Addr != "default" || local.Prefix != "" || first.PoolSize != 10 {
		t.Fatalf("default: %+v local=%+v", first, local)
	}
	var second Connection
	if err := second.Bind(store, "custom", "queue.redis", &local); err != nil {
		t.Fatal(err)
	}
	if second.Addr != "custom" || second.DB != 0 || second.Password != "" || second.DialTimeout != 3*time.Second || local.Prefix != "own" {
		t.Fatalf("named: %+v local=%+v", second, local)
	}
}
