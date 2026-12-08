package route

import "net/http"

// SetRequest replaces the request used by this context.
func (ctx *Context) SetRequest(request *http.Request) {
	ctx.request = request
	ctx.queryValues = nil
	ctx.queryParsed = false
	if request != nil {
		ctx.reqCtx = request.Context()
		ctx.reqCtxDirty = false
		if ctx.scope != nil {
			ctx.scope.SetContext(ctx.reqCtx)
		}
	} else {
		ctx.reqCtx = nil
		ctx.reqCtxDirty = false
	}
}
