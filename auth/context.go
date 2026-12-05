package auth

import "context"

type infoContextKey struct{}

// WithInfo propagates the authenticated identity to services, tools, and events.
func WithInfo(ctx context.Context, info *Info) context.Context {
	return context.WithValue(ctx, infoContextKey{}, info)
}

// InfoFromContext returns the identity supplied by authentication middleware.
func InfoFromContext(ctx context.Context) *Info {
	if ctx == nil {
		return nil
	}
	info, _ := ctx.Value(infoContextKey{}).(*Info)
	return info
}
