package openapi

import (
	"crypto/subtle"
	"net/http"
	"sort"
	"strings"

	"github.com/duxweb/runa/config"
	"github.com/duxweb/runa/route"
)

// BasicAuthAccount holds one HTTP Basic Auth username/password pair.
type BasicAuthAccount struct {
	Username string `toml:"username" json:"username"`
	Password string `toml:"password" json:"password"`
}

// BasicAuthConfig configures HTTP Basic Auth for an OpenAPI document domain.
// Credentials may be provided as a single username/password pair, a list of
// users, and/or an accounts map; all valid non-empty pairs are accepted.
type BasicAuthConfig struct {
	Realm    string             `toml:"realm" json:"realm"`
	Username string             `toml:"username" json:"username"`
	Password string             `toml:"password" json:"password"`
	Users    []BasicAuthAccount `toml:"users" json:"users"`
	Accounts map[string]string  `toml:"accounts" json:"accounts"`
}

func (cfg BasicAuthConfig) normalizedAccounts() []BasicAuthAccount {
	seen := make(map[string]int)
	out := make([]BasicAuthAccount, 0, 1+len(cfg.Users)+len(cfg.Accounts))
	add := func(username, password string) {
		if username == "" || password == "" {
			return
		}
		if idx, exists := seen[username]; exists {
			out[idx].Password = password
			return
		}
		seen[username] = len(out)
		out = append(out, BasicAuthAccount{Username: username, Password: password})
	}
	add(cfg.Username, cfg.Password)
	for _, user := range cfg.Users {
		add(user.Username, user.Password)
	}
	if len(cfg.Accounts) > 0 {
		keys := make([]string, 0, len(cfg.Accounts))
		for k := range cfg.Accounts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			add(k, cfg.Accounts[k])
		}
	}
	return out
}

func sanitizeRealm(realm string) string {
	realm = strings.TrimSpace(realm)
	realm = strings.ReplaceAll(realm, "\"", "")
	realm = strings.ReplaceAll(realm, "\r", "")
	realm = strings.ReplaceAll(realm, "\n", "")
	if realm == "" {
		return "OpenAPI Docs"
	}
	return realm
}

// BasicAuthMiddleware builds a constant-time HTTP Basic Auth middleware for OpenAPI routes.
func BasicAuthMiddleware(cfg BasicAuthConfig) route.Middleware {
	accounts := cfg.normalizedAccounts()
	if len(accounts) == 0 {
		return func(next route.Handler) route.Handler { return next }
	}
	headerValue := `Basic realm="` + sanitizeRealm(cfg.Realm) + `"`
	return func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			username, password, ok := ctx.Request().BasicAuth()
			matched := 0
			if ok {
				userBytes := []byte(username)
				passBytes := []byte(password)
				for _, account := range accounts {
					userOK := subtle.ConstantTimeCompare(userBytes, []byte(account.Username))
					passOK := subtle.ConstantTimeCompare(passBytes, []byte(account.Password))
					matched |= userOK & passOK
				}
			}
			if matched == 1 {
				return next(ctx)
			}
			ctx.Response().Header().Set("WWW-Authenticate", headerValue)
			ctx.Response().Header().Set("Cache-Control", "no-store")
			return ctx.Error(http.StatusUnauthorized, "Unauthorized")
		}
	}
}

func (cfg Config) effectiveMiddlewares() []route.Middleware {
	var middlewares []route.Middleware
	if cfg.BasicAuth != nil && len(cfg.BasicAuth.normalizedAccounts()) > 0 {
		middlewares = append(middlewares, BasicAuthMiddleware(*cfg.BasicAuth))
	}
	for _, mw := range cfg.Middlewares {
		if mw != nil {
			middlewares = append(middlewares, mw)
		}
	}
	return middlewares
}

func applyStoreConfig(doc Config, store *config.Store) Config {
	if store == nil {
		return doc
	}
	name := doc.Name
	if name == "" {
		name = "default"
	}
	prefixes := []string{
		"app.openapi",
		"openapi",
		"app.openapi." + name,
		"openapi." + name,
	}
	for _, prefix := range prefixes {
		if store.Has(prefix + ".enabled") {
			doc.Disabled = !store.Get[bool](prefix+".enabled", true)
		}
		if store.Has(prefix + ".basic_auth") {
			var ba BasicAuthConfig
			if err := store.Bind(prefix+".basic_auth", &ba); err == nil {
				if len(ba.normalizedAccounts()) > 0 {
					copied := ba
					doc.BasicAuth = &copied
				} else if ba.Realm != "" && doc.BasicAuth != nil {
					copied := *doc.BasicAuth
					copied.Realm = ba.Realm
					doc.BasicAuth = &copied
				}
			}
		}
	}
	return doc
}
