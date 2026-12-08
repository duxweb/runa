package static

import (
	"net/http"
	"path"
	"strings"

	"github.com/duxweb/runa/route"
)

// Config configures static file middleware.
type Config struct {
	Next  func(*route.Context) bool
	Root  http.FileSystem
	Path  string
	Index bool
}

// New creates static file middleware.
func New(configs ...Config) route.Middleware {
	config := firstConfig(configs...)
	var server http.Handler
	if config.Root != nil {
		server = http.FileServer(config.Root)
	}
	return func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			if config.Root == nil {
				if next != nil {
					return next(ctx)
				}
				http.NotFound(ctx.Response(), ctx.Request())
				return nil
			}
			if config.Next != nil && config.Next(ctx) {
				return next(ctx)
			}
			requestPath := ctx.Request().URL.Path
			if !matchPrefix(requestPath, config.Path) {
				return next(ctx)
			}
			if !config.Index && strings.HasSuffix(requestPath, "/") {
				return next(ctx)
			}

			targetPath := stripPrefix(requestPath, config.Path)
			file, err := config.Root.Open(targetPath)
			if err != nil {
				return next(ctx)
			}
			info, statErr := file.Stat()
			_ = file.Close()
			if statErr != nil {
				return next(ctx)
			}
			if info.IsDir() {
				if !config.Index {
					return next(ctx)
				}
				indexFile, indexErr := config.Root.Open(path.Join(targetPath, "index.html"))
				if indexErr != nil {
					return next(ctx)
				}
				_ = indexFile.Close()
			}

			request := ctx.Request().Clone(ctx.Request().Context())
			request.URL.Path = targetPath
			server.ServeHTTP(ctx.Response(), request)
			return nil
		}
	}
}

func firstConfig(configs ...Config) Config {
	config := Config{Path: "/"}
	if len(configs) > 0 {
		provided := configs[0]
		if provided.Next != nil {
			config.Next = provided.Next
		}
		if provided.Root != nil {
			config.Root = provided.Root
		}
		if provided.Path != "" {
			config.Path = cleanPrefix(provided.Path)
		}
		config.Index = provided.Index
	}
	return config
}

func cleanPrefix(value string) string {
	if value == "" || value == "/" {
		return "/"
	}
	if !strings.HasPrefix(value, "/") {
		value = "/" + value
	}
	return strings.TrimRight(value, "/")
}

func matchPrefix(requestPath string, prefix string) bool {
	if prefix == "/" {
		return true
	}
	return requestPath == prefix || strings.HasPrefix(requestPath, prefix+"/")
}

func stripPrefix(requestPath string, prefix string) string {
	if prefix == "/" {
		return path.Clean("/" + requestPath)
	}
	trimmed := strings.TrimPrefix(requestPath, prefix)
	if trimmed == "" {
		return "/"
	}
	return path.Clean("/" + trimmed)
}
