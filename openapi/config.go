package openapi

import "github.com/duxweb/runa/route"

// Option configures an OpenAPI document domain.
type Option func(*Config)

// Config stores OpenAPI document domain config.
type Config struct {
	Name        string
	Title       string
	Version     string
	Description string
	Servers     []ServerInfo
	JSONPath    string
	UIPath      string
	Viewer      Viewer
	Middlewares []route.Middleware
	BasicAuth   *BasicAuthConfig
	Disabled    bool
}

// ServerInfo describes an OpenAPI server.
type ServerInfo struct {
	URL         string `json:"url"`
	Description string `json:"description,omitempty"`
}

// Title sets document title.
func Title(value string) Option {
	return func(config *Config) { config.Title = value }
}

// Version sets document version.
func Version(value string) Option {
	return func(config *Config) { config.Version = value }
}

// Description sets document description.
func Description(value string) Option {
	return func(config *Config) { config.Description = value }
}

// ServerURL appends a document server.
func ServerURL(url string, description ...string) Option {
	return func(config *Config) {
		item := ServerInfo{URL: url}
		if len(description) > 0 {
			item.Description = description[0]
		}
		config.Servers = append(config.Servers, item)
	}
}

// Server appends a document server.
func Server(url string, description ...string) Option {
	return ServerURL(url, description...)
}

// JSON sets JSON output path.
func JSON(path string) Option {
	return func(config *Config) { config.JSONPath = path }
}

// UI sets UI output path.
func UI(path string, viewers ...Viewer) Option {
	return func(config *Config) {
		config.UIPath = path
		if len(viewers) > 0 && viewers[0] != nil {
			config.Viewer = viewers[0]
		}
	}
}

// Middleware attaches one or more route middlewares to both the OpenAPI JSON and UI endpoints.
func Middleware(middlewares ...route.Middleware) Option {
	return func(config *Config) {
		for _, mw := range middlewares {
			if mw != nil {
				config.Middlewares = append(config.Middlewares, mw)
			}
		}
	}
}

// BasicAuth protects both the OpenAPI JSON and UI endpoints with a single HTTP Basic Auth credential pair.
func BasicAuth(username, password string, realm ...string) Option {
	return func(config *Config) {
		cfg := BasicAuthConfig{
			Username: username,
			Password: password,
		}
		if len(realm) > 0 {
			cfg.Realm = realm[0]
		}
		config.BasicAuth = &cfg
	}
}

// BasicAuthUsers protects both the OpenAPI JSON and UI endpoints with multiple HTTP Basic Auth accounts.
func BasicAuthUsers(accounts map[string]string, realm ...string) Option {
	return func(config *Config) {
		copied := make(map[string]string, len(accounts))
		for k, v := range accounts {
			copied[k] = v
		}
		cfg := BasicAuthConfig{
			Accounts: copied,
		}
		if len(realm) > 0 {
			cfg.Realm = realm[0]
		}
		config.BasicAuth = &cfg
	}
}

// Enabled toggles whether the OpenAPI JSON and UI endpoints are mounted.
func Enabled(enabled bool) Option {
	return func(config *Config) {
		config.Disabled = !enabled
	}
}
