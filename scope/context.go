package scope

import "context"

type contextKey struct{}

// WithContext makes the runtime scope available to services receiving a context.
func WithContext(ctx context.Context, value *Scope) context.Context {
	return context.WithValue(ctx, contextKey{}, value)
}

// FromContext returns the scope attached to a request or job.
func FromContext(ctx context.Context) *Scope {
	if ctx == nil {
		return nil
	}
	value, _ := ctx.Value(contextKey{}).(*Scope)
	return value
}
