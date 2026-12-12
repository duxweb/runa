package route

// Get registers a typed GET route.
func Get[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "GET", path, handler)
}

// Post registers a typed POST route.
func Post[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "POST", path, handler)
}

// Put registers a typed PUT route.
func Put[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "PUT", path, handler)
}

// Patch registers a typed PATCH route.
func Patch[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "PATCH", path, handler)
}

// Delete registers a typed DELETE route.
func Delete[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "DELETE", path, handler)
}

// Options registers a typed OPTIONS route.
func Options[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "OPTIONS", path, handler)
}

// Head registers a typed HEAD route.
func Head[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "HEAD", path, handler)
}

// Any registers a typed route for common HTTP methods.
func Any[In any, Out any](target Target, path string, handler TypedHandler[In, Out]) *Route {
	return HandleTyped(target, "ANY", path, handler)
}

// HandleTyped binds input, renders output and records a schema for the selected method.
func HandleTyped[In any, Out any](target Target, method string, path string, handler TypedHandler[In, Out]) *Route {
	route := target.RouteGroup().Handle(method, path, func(ctx *Context) error {
		input, err := ctx.Input[In]()
		if err != nil {
			return err
		}
		output, err := handler(ctx, input)
		if err != nil {
			return err
		}
		return ctx.RenderOutput(output)
	})
	return route.Schema(TypedSchema[In, Out]())
}
