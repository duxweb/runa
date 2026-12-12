package route

import (
	"context"
	"log/slog"
	"reflect"
	"strings"
)

// LoggerProvider returns named loggers without coupling route to a log package.
type LoggerProvider interface {
	Get(name string) *slog.Logger
}

// Renderer renders templates without coupling route to a view package.
type Renderer interface {
	RenderString(ctx interface{ Context() context.Context }, domain string, name string, data any) (string, error)
}

// AssetResolver resolves public asset URLs without coupling route to an asset package.
type AssetResolver interface {
	URL(domain string, path string) string
}

type serviceNotFound struct{}

// Service returns an app-scoped service injected by the route registry.
func (ctx *Context) Service[T any](name ...string) T {
	var zero T
	if ctx == nil || (ctx.services == nil && ctx.servicesByType == nil) {
		return zero
	}
	key := ""
	if len(name) > 0 {
		key = strings.TrimSpace(name[0])
	}
	if key != "" {
		if value, ok := ctx.services[key].(T); ok {
			return value
		}
	}
	targetType := reflect.TypeFor[T]()
	if ctx.servicesByType != nil {
		if value, ok := ctx.servicesByType[targetType].(T); ok {
			return value
		}
	}
	if ctx.serviceCache != nil {
		if cached, ok := ctx.serviceCache.Load(targetType); ok {
			if _, missing := cached.(serviceNotFound); missing {
				return zero
			}
			if typed, ok := cached.(T); ok {
				return typed
			}
		}
	}
	if value, ok := ctx.services[typeKeyFromType(targetType)].(T); ok {
		if ctx.serviceCache != nil {
			ctx.serviceCache.Store(targetType, value)
		}
		return value
	}
	for _, value := range ctx.services {
		if typed, ok := value.(T); ok {
			if ctx.serviceCache != nil {
				ctx.serviceCache.Store(targetType, typed)
			}
			return typed
		}
	}
	if ctx.serviceCache != nil {
		ctx.serviceCache.Store(targetType, serviceNotFound{})
	}
	return zero
}

func typeKeyOf[T any]() string {
	return typeKeyFromType(reflect.TypeOf((*T)(nil)).Elem())
}

func typeKey(value any) string {
	if value == nil {
		return ""
	}
	return typeKeyFromType(reflect.TypeOf(value))
}

func typeKeyFromType(typ reflect.Type) string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.PkgPath() == "" {
		return typ.String()
	}
	return typ.PkgPath() + "." + typ.Name()
}

// LookupService looks up an exact concrete service type during module boot
// without copying the service registry or requiring a request context.
func (registry *Registry) LookupService[T any]() (T, bool) {
	var zero T
	if registry == nil {
		return zero, false
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	value, ok := registry.servicesByType[reflect.TypeFor[T]()].(T)
	return value, ok
}
