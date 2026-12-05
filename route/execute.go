package route

// compile composes route middleware and handler once.
func (route *Route) compile() Handler {
	handler := route.Handler
	if handler == nil {
		return func(*Context) error { return nil }
	}
	for i := len(route.Middlewares) - 1; i >= 0; i-- {
		middleware := route.Middlewares[i]
		if middleware != nil {
			handler = middleware(handler)
		}
	}
	return handler
}

// run executes route middleware and handler.
func (route *Route) run(ctx *Context) error {
	return route.compile()(ctx)
}
