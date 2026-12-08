package route

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"

	"github.com/duxweb/runa/config"
)

func buildRuntime(registry *Registry) (http.Handler, error) {
	return buildRuntimeFor(registry, registry.Routes())
}

func buildRuntimeFor(registry *Registry, routes []*Route) (http.Handler, error) {
	mux := http.NewServeMux()
	fallback := http.NewServeMux()
	appPipeline := registry.ErrorPipeline()
	appEnvelope := registry.EnvelopeDef()
	appLang := registry.LangConfig()
	appLang.Default = strings.TrimSpace(appLang.Default)
	appTranslator := registry.TranslatorDef()
	appConfig := registry.ConfigDef()
	appServices := registry.Services()
	appServicesByType := registry.servicesByTypeSnapshot()
	serviceCache := &sync.Map{}
	hasFallback := false
	hasHostRoutes := false
	staticGet := make(map[string]http.HandlerFunc)
	staticPost := make(map[string]http.HandlerFunc)
	staticPut := make(map[string]http.HandlerFunc)
	staticDelete := make(map[string]http.HandlerFunc)
	staticPatch := make(map[string]http.HandlerFunc)
	methodsByPath := make(map[string]map[string]bool, len(routes))
	registeredMethods := make(map[string]bool, 8)
	hasWildcards := false
	for _, item := range routes {
		snapshot := *item
		route := &snapshot
		target := mux
		if route.FallbackRoute {
			target = fallback
			hasFallback = true
		}
		if route.EnvelopeDef == nil && !route.RawResponse {
			route.EnvelopeDef = appEnvelope
		}
		if !strings.HasPrefix(route.Path, "/") {
			hasHostRoutes = true
		}
		if strings.Contains(route.Path, "{") {
			hasWildcards = true
		}
		set := methodsByPath[route.Path]
		if set == nil {
			set = make(map[string]bool, 2)
			methodsByPath[route.Path] = set
		}
		if route.Method == "ANY" {
			for _, m := range probeHTTPMethods {
				set[m] = true
				registeredMethods[m] = true
			}
		} else {
			set[route.Method] = true
			registeredMethods[route.Method] = true
		}
		compiled := route.compile()
		pipeline := route.errorPipeline(appPipeline)
		handler := func(writer http.ResponseWriter, request *http.Request) {
			ctx := acquireContext(writer, request, route)
			injectContext(ctx, appLang, appTranslator, appConfig, appServices, appServicesByType, serviceCache)
			defer func() {
				if value := recover(); value != nil {
					if ctx.recorder.Written() {
						logServerError(ctx, newPanicError(value))
					} else {
						_ = pipeline.Handle(ctx, newPanicError(value))
					}
				}
				releaseContext(ctx)
			}()
			if err := compiled(ctx); err != nil {
				if ctx.recorder.Written() {
					logServerError(ctx, err)
					return
				}
				_ = pipeline.Handle(ctx, err)
			}
		}
		if route.Method == "ANY" {
			if err := handle(target, route.Path, handler); err != nil {
				return nil, err
			}
			continue
		}
		if err := handle(target, route.Method+" "+route.Path, handler); err != nil {
			return nil, err
		}
		if !route.FallbackRoute && strings.HasPrefix(route.Path, "/") && !strings.ContainsAny(route.Path, "{}") && (route.Path == "/" || !strings.HasSuffix(route.Path, "/")) {
			switch route.Method {
			case http.MethodGet:
				staticGet[route.Path] = handler
			case http.MethodPost:
				staticPost[route.Path] = handler
			case http.MethodPut:
				staticPut[route.Path] = handler
			case http.MethodDelete:
				staticDelete[route.Path] = handler
			case http.MethodPatch:
				staticPatch[route.Path] = handler
			}
		}
	}
	if hasHostRoutes {
		staticGet = nil
		staticPost = nil
		staticPut = nil
		staticDelete = nil
		staticPatch = nil
	}

	pathIndex, allowByPath, pathIndexConflict := buildMethodIndex(methodsByPath, registeredMethods, hasWildcards, mux, fallback, hasFallback)
	mh := &muxHandler{
		mux:               mux,
		fallback:          fallback,
		hasFallback:       hasFallback,
		staticGet:         staticGet,
		staticPost:        staticPost,
		staticPut:         staticPut,
		staticDelete:      staticDelete,
		staticPatch:       staticPatch,
		pathIndex:         pathIndex,
		allowByPath:       allowByPath,
		pathIndexConflict: pathIndexConflict,
		registeredMethods: orderedMethods(registeredMethods),
		pipeline:          appPipeline,
		lang:              appLang,
		translator:        appTranslator,
		config:            appConfig,
		services:          appServices,
		servicesByType:    appServicesByType,
		serviceCache:      serviceCache,
	}
	if hasFallback {
		_ = handle(fallback, "/", mh.serveMiss)
		_ = handle(mux, "/", fallback.ServeHTTP)
	} else {
		_ = handle(mux, "/", mh.serveMiss)
	}
	return mh, nil
}

func handle(mux *http.ServeMux, pattern string, handler http.HandlerFunc) (err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("route pattern %q: %v", pattern, value)
		}
	}()
	mux.HandleFunc(pattern, handler)
	return nil
}

func extractRouteParams(names []string, request *http.Request) map[string]string {
	if len(names) == 0 {
		return nil
	}
	params := make(map[string]string, len(names))
	for _, name := range names {
		params[name] = request.PathValue(name)
	}
	return params
}

func paramNames(path string) []string {
	items := make([]string, 0)
	for _, part := range strings.Split(path, "/") {
		if !strings.HasPrefix(part, "{") || !strings.HasSuffix(part, "}") {
			continue
		}
		name := strings.TrimSuffix(strings.TrimPrefix(part, "{"), "}")
		name = strings.TrimSuffix(name, "...")
		if name != "" && name != "$" {
			items = append(items, name)
		}
	}
	return items
}

var probeHTTPMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

func noopHTTPHandler(http.ResponseWriter, *http.Request) {}

func orderedMethods(set map[string]bool) []string {
	methods := make([]string, 0, len(set))
	for _, method := range probeHTTPMethods {
		if !set[method] {
			continue
		}
		if method == "HEAD" && set["GET"] {
			continue
		}
		methods = append(methods, method)
	}
	return methods
}

func buildMethodIndex(
	methodsByPath map[string]map[string]bool,
	registeredMethods map[string]bool,
	hasWildcards bool,
	mux *http.ServeMux,
	fallback *http.ServeMux,
	hasFallback bool,
) (*http.ServeMux, map[string]string, bool) {
	pathIndex := http.NewServeMux()
	allowByPath := make(map[string]string, len(methodsByPath))
	conflict := false
	for path, methodSet := range methodsByPath {
		if err := handle(pathIndex, path, noopHTTPHandler); err != nil {
			conflict = true
		}
		if hasWildcards && !strings.Contains(path, "{") && strings.HasPrefix(path, "/") {
			probe := &http.Request{URL: &url.URL{Path: path}}
			for _, method := range probeHTTPMethods {
				if methodSet[method] || !registeredMethods[method] {
					continue
				}
				probe.Method = method
				if _, pat := mux.Handler(probe); pat != "" {
					methodSet[method] = true
					continue
				}
				if hasFallback {
					if _, pat := fallback.Handler(probe); pat != "" {
						methodSet[method] = true
					}
				}
			}
		}
		allowByPath[path] = strings.Join(orderedMethods(methodSet), ", ")
	}
	return pathIndex, allowByPath, conflict
}

type muxHandler struct {
	mux               *http.ServeMux
	fallback          *http.ServeMux
	hasFallback       bool
	staticGet         map[string]http.HandlerFunc
	staticPost        map[string]http.HandlerFunc
	staticPut         map[string]http.HandlerFunc
	staticDelete      map[string]http.HandlerFunc
	staticPatch       map[string]http.HandlerFunc
	pathIndex         *http.ServeMux
	allowByPath       map[string]string
	pathIndexConflict bool
	registeredMethods []string
	pipeline          ErrorPipeline
	lang              Lang
	translator        Translator
	config            *config.Store
	services          map[string]any
	servicesByType    map[reflect.Type]any
	serviceCache      *sync.Map
}

func (handler *muxHandler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	switch request.Method {
	case http.MethodGet:
		if h := handler.staticGet[request.URL.Path]; h != nil {
			h(writer, request)
			return
		}
	case http.MethodPost:
		if h := handler.staticPost[request.URL.Path]; h != nil {
			h(writer, request)
			return
		}
	case http.MethodPut:
		if h := handler.staticPut[request.URL.Path]; h != nil {
			h(writer, request)
			return
		}
	case http.MethodDelete:
		if h := handler.staticDelete[request.URL.Path]; h != nil {
			h(writer, request)
			return
		}
	case http.MethodPatch:
		if h := handler.staticPatch[request.URL.Path]; h != nil {
			h(writer, request)
			return
		}
	}
	handler.mux.ServeHTTP(writer, request)
}

func (handler *muxHandler) serveMiss(writer http.ResponseWriter, request *http.Request) {
	ctx := acquireContext(writer, request, nil)
	ctx.writer = writer
	defer releaseContext(ctx)
	injectContext(ctx, handler.lang, handler.translator, handler.config, handler.services, handler.servicesByType, handler.serviceCache)
	if allow := handler.allowedMethods(request); allow != "" {
		writer.Header().Set("Allow", allow)
		_ = handler.pipeline.Handle(ctx, errMethodNotAllowed)
		return
	}
	_ = handler.pipeline.Handle(ctx, errNotFound)
}

func (handler *muxHandler) allowedMethods(request *http.Request) string {
	if len(handler.allowByPath) == 0 {
		return ""
	}
	if !handler.pathIndexConflict {
		_, pattern := handler.pathIndex.Handler(request)
		if pattern == "" {
			return ""
		}
		return handler.allowByPath[pattern]
	}
	probe := http.Request{
		Method: request.Method,
		URL:    request.URL,
		Host:   request.Host,
	}
	methods := make([]string, 0, len(handler.registeredMethods))
	for _, method := range handler.registeredMethods {
		probe.Method = method
		_, pat := handler.mux.Handler(&probe)
		if pat != "" && pat != "/" {
			methods = append(methods, method)
			continue
		}
		if handler.hasFallback {
			if _, fpat := handler.fallback.Handler(&probe); fpat != "" && fpat != "/" {
				methods = append(methods, method)
			}
		}
	}
	return strings.Join(methods, ", ")
}

func injectContext(
	ctx *Context,
	lang Lang,
	translator Translator,
	config *config.Store,
	services map[string]any,
	servicesByType map[reflect.Type]any,
	serviceCache *sync.Map,
) {
	ctx.setLangRuntime(lang, translator)
	if ctx.request != nil && len(ctx.request.Header) > 0 {
		if vals := ctx.request.Header["X-Request-Id"]; len(vals) > 0 && vals[0] != "" {
			s := ctx.ensureScope()
			if s.Get("trace_id") == nil {
				s.Set("trace_id", vals[0])
			}
		}
	}
	ctx.config = config
	ctx.services = services
	ctx.servicesByType = servicesByType
	ctx.serviceCache = serviceCache
}
