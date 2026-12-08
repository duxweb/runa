package cors

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/duxweb/runa/route"
)

// Config configures CORS middleware.
type Config struct {
	Next          func(*route.Context) bool
	AllowOrigins  []string
	AllowMethods  []string
	AllowHeaders  []string
	ExposeHeaders []string
	Credentials   bool
	MaxAge        int
}

type compiledConfig struct {
	config        Config
	wildcard      bool
	allowMethods  string
	allowHeaders  string
	exposeHeaders string
	maxAge        string
}

// New creates CORS middleware.
func New(configs ...Config) route.Middleware {
	config := firstConfig(configs...)
	compiled := compiledConfig{
		config:        config,
		wildcard:      slices.Contains(config.AllowOrigins, "*"),
		allowMethods:  strings.Join(config.AllowMethods, ", "),
		allowHeaders:  strings.Join(config.AllowHeaders, ", "),
		exposeHeaders: strings.Join(config.ExposeHeaders, ", "),
	}
	if config.MaxAge > 0 {
		compiled.maxAge = strconv.Itoa(config.MaxAge)
	}
	return func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			if config.Next != nil && config.Next(ctx) {
				return next(ctx)
			}
			addVaryOrigin(ctx.Response().Header())
			origin := ctx.Header[string]("Origin")
			if origin == "" {
				return next(ctx)
			}
			if allowedOrigin(origin, config.AllowOrigins) {
				applyHeaders(ctx, origin, compiled)
			}
			if ctx.Request().Method == http.MethodOptions && ctx.Header[string]("Access-Control-Request-Method") != "" {
				ctx.Response().WriteHeader(http.StatusNoContent)
				return nil
			}
			return next(ctx)
		}
	}
}

func firstConfig(configs ...Config) Config {
	config := Config{
		AllowOrigins: []string{"*"},
		AllowMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders: []string{"Authorization", "Content-Type", "X-Requested-With"},
	}
	if len(configs) > 0 {
		provided := configs[0]
		if provided.Next != nil {
			config.Next = provided.Next
		}
		if provided.AllowOrigins != nil {
			config.AllowOrigins = provided.AllowOrigins
		}
		if provided.AllowMethods != nil {
			config.AllowMethods = provided.AllowMethods
		}
		if provided.AllowHeaders != nil {
			config.AllowHeaders = provided.AllowHeaders
		}
		if provided.ExposeHeaders != nil {
			config.ExposeHeaders = provided.ExposeHeaders
		}
		config.Credentials = provided.Credentials
		config.MaxAge = provided.MaxAge
	}
	return config
}

func allowedOrigin(origin string, allowed []string) bool {
	for _, item := range allowed {
		if item == "*" || item == origin {
			return true
		}
	}
	return false
}

func addVaryOrigin(header http.Header) {
	for _, existing := range header.Values("Vary") {
		for _, token := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "Origin") {
				return
			}
		}
	}
	header.Add("Vary", "Origin")
}

func applyHeaders(ctx *route.Context, origin string, compiled compiledConfig) {
	header := ctx.Response().Header()
	if compiled.wildcard && !compiled.config.Credentials {
		header.Set("Access-Control-Allow-Origin", "*")
	} else {
		header.Set("Access-Control-Allow-Origin", origin)
	}
	if compiled.allowMethods != "" {
		header.Set("Access-Control-Allow-Methods", compiled.allowMethods)
	}
	if compiled.allowHeaders != "" {
		header.Set("Access-Control-Allow-Headers", compiled.allowHeaders)
	}
	if compiled.exposeHeaders != "" {
		header.Set("Access-Control-Expose-Headers", compiled.exposeHeaders)
	}
	if compiled.config.Credentials {
		header.Set("Access-Control-Allow-Credentials", "true")
	}
	if compiled.maxAge != "" {
		header.Set("Access-Control-Max-Age", compiled.maxAge)
	}
}
