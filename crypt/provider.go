package crypt

import (
	"context"
	"os"
	"strings"

	"github.com/duxweb/runa/config"
	"github.com/duxweb/runa/provider"
)

// Option configures the crypt provider.
type Option func(*providerConfig)

type providerConfig struct {
	secret          string
	previousSecrets []string
}

// Secret sets an explicit primary secret instead of reading from config.
func Secret(secret string) Option {
	return func(cfg *providerConfig) {
		cfg.secret = secret
	}
}

// PreviousSecrets configures fallback secrets for decryption rotation.
func PreviousSecrets(secrets ...string) Option {
	return func(cfg *providerConfig) {
		cfg.previousSecrets = append(cfg.previousSecrets, secrets...)
	}
}

// ConfigureFromStore loads app.secret / runa.secret (or APP_SECRET / RUNA_SECRET)
// and optional previous_secrets into c. If no secret is configured, c keeps its existing keys.
func ConfigureFromStore(c *Cipher, store *config.Store) error {
	if c == nil {
		return nil
	}
	secret := ""
	var previous []string
	if store != nil {
		for _, key := range []string{"app.secret", "runa.secret"} {
			if value := strings.TrimSpace(store.GetString(key, "")); value != "" {
				secret = value
				break
			}
		}
		for _, key := range []string{"app.previous_secrets", "runa.previous_secrets"} {
			if store.Has(key) {
				var items []string
				if err := store.Bind(key, &items); err == nil && len(items) > 0 {
					previous = append(previous, items...)
				}
			}
		}
	}
	if secret == "" {
		for _, env := range []string{"APP_SECRET", "RUNA_SECRET"} {
			if value := strings.TrimSpace(os.Getenv(env)); value != "" {
				secret = value
				break
			}
		}
	}
	if secret == "" {
		return nil
	}
	return c.SetKeys(secret, previous...)
}

type providerItem struct {
	provider.Base
	cfg    providerConfig
	cipher *Cipher
}

// Provider installs *crypt.Cipher into Runa's DI container, automatically reading
// app.secret and app.previous_secrets from config/app.toml (or APP_SECRET / RUNA_SECRET).
func Provider(options ...Option) provider.Provider {
	var cfg providerConfig
	for _, opt := range options {
		if opt != nil {
			opt(&cfg)
		}
	}
	var c *Cipher
	if strings.TrimSpace(cfg.secret) != "" {
		c, _ = New(cfg.secret, cfg.previousSecrets...)
	} else {
		c = NewEphemeral()
	}
	return &providerItem{cfg: cfg, cipher: c}
}

func (*providerItem) Name() string  { return "crypt" }
func (*providerItem) Priority() int { return -500 }

func (item *providerItem) Init(_ context.Context, ctx provider.Context) error {
	provider.ProvideValueOnce(ctx, item.cipher)
	defaultPath := defaultAppConfigPath(ctx.App())
	return ctx.RegisterCommand(
		keyCommand{defaultPath: defaultPath},
		rotateCommand{defaultPath: defaultPath},
	)
}

func (item *providerItem) Register(ctx provider.Context) error {
	if strings.TrimSpace(item.cfg.secret) != "" {
		return nil
	}
	store, _ := provider.Invoke[*config.Store](ctx)
	return ConfigureFromStore(item.cipher, store)
}
