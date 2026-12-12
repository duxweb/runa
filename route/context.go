package route

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"sync"

	"github.com/duxweb/runa/config"
	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/scope"
)

// Context is Runa's HTTP request context.
type Context struct {
	writer      http.ResponseWriter
	recorder    StatusRecorder
	request     *http.Request
	reqCtx      context.Context
	reqCtxDirty bool
	route       *Route
	params      map[string]string
	scope       *scope.Scope
	requestID   string
	status      int

	lang           string
	defaultLang    string
	langSources    []LangSource
	translator     Translator
	config         *config.Store
	services       map[string]any
	servicesByType map[reflect.Type]any
	serviceCache   *sync.Map
	savers         []func(context.Context) error
	viewDomain     string
	queryValues    url.Values
	queryParsed    bool
}

var contextPool = sync.Pool{
	New: func() any {
		return &Context{}
	},
}

func acquireContext(writer http.ResponseWriter, request *http.Request, r *Route) *Context {
	ctx := contextPool.Get().(*Context)
	ctx.recorder.writer = writer
	ctx.recorder.status = 0
	ctx.writer = &ctx.recorder
	ctx.request = request
	if request != nil {
		ctx.reqCtx = request.Context()
	}
	ctx.route = r
	return ctx
}

func releaseContext(ctx *Context) {
	if ctx.scope != nil {
		_ = ctx.scope.Close()
	}
	*ctx = Context{}
	contextPool.Put(ctx)
}

func (ctx *Context) ensureScope() *scope.Scope {
	if ctx.scope != nil {
		return ctx.scope
	}
	baseCtx := ctx.reqCtx
	if baseCtx == nil && ctx.request != nil {
		baseCtx = ctx.request.Context()
	}
	currentScope := scope.New(baseCtx, scope.HTTP)
	if baseCtx != nil {
		if previous := scope.FromContext(baseCtx); previous != nil && previous != currentScope {
			for key, value := range previous.Locals() {
				currentScope.Set(key, value)
			}
		}
	}
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	wrapped := scope.WithContext(baseCtx, currentScope)
	ctx.reqCtx = wrapped
	ctx.reqCtxDirty = true
	currentScope.SetContext(wrapped)
	if ctx.request != nil && len(ctx.request.Header) > 0 {
		if vals := ctx.request.Header["X-Request-Id"]; len(vals) > 0 && vals[0] != "" && currentScope.Get("trace_id") == nil {
			currentScope.Set("trace_id", vals[0])
		}
	}
	if ctx.lang != "" {
		currentScope.Set("language", ctx.lang)
	}
	if ctx.requestID != "" && currentScope.Get(LocalRequestID) == nil {
		currentScope.Set(LocalRequestID, ctx.requestID)
	}
	ctx.scope = currentScope
	return currentScope
}

// SetRequestID sets the current request ID without forcing eager scope allocation.
func (ctx *Context) SetRequestID(id string) *Context {
	ctx.requestID = id
	if ctx.scope != nil {
		ctx.scope.Set(LocalRequestID, id)
	}
	return ctx
}

// NewContext creates a route context.
func NewContext(writer http.ResponseWriter, request *http.Request, route *Route, params map[string]string, requestScope ...*scope.Scope) *Context {
	currentScope := firstScope(requestScope...)
	if currentScope == nil {
		currentScope = scope.New(request.Context(), scope.HTTP)
	}
	if previous := scope.FromContext(request.Context()); previous != nil && previous != currentScope {
		for key, value := range previous.Locals() {
			currentScope.Set(key, value)
		}
	}
	reqCtx := scope.WithContext(request.Context(), currentScope)
	request = request.WithContext(reqCtx)
	currentScope.SetContext(reqCtx)
	return &Context{
		writer:  writer,
		request: request,
		reqCtx:  reqCtx,
		route:   route,
		params:  params,
		scope:   currentScope,
	}
}

// Request returns the underlying request.
func (ctx *Context) Request() *http.Request {
	if ctx.reqCtxDirty && ctx.request != nil && ctx.reqCtx != nil {
		ctx.request = ctx.request.WithContext(ctx.reqCtx)
		ctx.reqCtxDirty = false
	}
	return ctx.request
}

// Body reads the request body and restores it for later reads.
func (ctx *Context) Body() ([]byte, error) {
	if ctx.request == nil || ctx.request.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(ctx.request.Body)
	if err != nil {
		return nil, err
	}
	ctx.request.Body = io.NopCloser(bytes.NewReader(body))
	return body, nil
}

// Context returns the request context.
func (ctx *Context) Context() context.Context {
	if ctx.reqCtx != nil {
		return ctx.reqCtx
	}
	if ctx.request == nil {
		return context.Background()
	}
	return ctx.request.Context()
}

// SetContext replaces the underlying request context.
func (ctx *Context) SetContext(value context.Context) *Context {
	if value == nil || ctx.request == nil {
		return ctx
	}
	ctx.reqCtx = value
	ctx.reqCtxDirty = true
	if ctx.scope != nil {
		ctx.scope.SetContext(value)
	}
	return ctx
}

// Response returns the underlying response writer.
func (ctx *Context) Response() http.ResponseWriter { return ctx.writer }

// Route returns the matched route metadata.
func (ctx *Context) Route() *Route { return ctx.route }

// Meta reads current route metadata cast to T.
func (ctx *Context) Meta[T any](key string, fallback ...T) T {
	if ctx == nil || ctx.route == nil {
		return core.Cast[T](nil, fallback...)
	}
	return ctx.route.MetaAs[T](key, fallback...)
}

// Scope returns the request scope.
func (ctx *Context) Scope() *scope.Scope { return ctx.ensureScope() }

// Clone returns a shallow copy of the context bound to a new response writer, request, and isolated scope.
func (ctx *Context) Clone(writer http.ResponseWriter, request *http.Request, childScope *scope.Scope) *Context {
	cloned := *ctx
	cloned.recorder = StatusRecorder{}
	cloned.reqCtxDirty = false
	if childScope == nil {
		var baseCtx context.Context
		if request != nil {
			baseCtx = request.Context()
		}
		kind := scope.HTTP
		if ctx.scope != nil {
			kind = ctx.scope.Kind()
		}
		childScope = scope.New(baseCtx, kind)
	}
	if ctx.scope != nil && ctx.scope != childScope {
		for key, value := range ctx.scope.Locals() {
			childScope.Set(key, value)
		}
	}
	if request != nil {
		reqCtx := scope.WithContext(request.Context(), childScope)
		request = request.WithContext(reqCtx)
		childScope.SetContext(reqCtx)
		cloned.reqCtx = reqCtx
	} else {
		cloned.reqCtx = nil
	}
	cloned.writer = writer
	cloned.request = request
	cloned.scope = childScope
	if request != ctx.request {
		cloned.queryValues = nil
		cloned.queryParsed = false
	}
	if len(ctx.savers) > 0 {
		cloned.savers = append([]func(context.Context) error(nil), ctx.savers...)
	} else {
		cloned.savers = nil
	}
	return &cloned
}

// ViewDomain sets the request-local default view domain.
func (ctx *Context) ViewDomain(name string) *Context {
	ctx.viewDomain = name
	return ctx
}

// Config returns the app config store or a named config view.
func (ctx *Context) Config(name ...string) *config.Store {
	if len(name) > 0 && name[0] != "" {
		return ctx.config.Scope(name[0])
	}
	return ctx.config
}

// AddSaver registers a response-time saver.
func (ctx *Context) AddSaver(save func(context.Context) error) {
	ctx.savers = append(ctx.savers, save)
}

// Param returns a path parameter cast to T.
func (ctx *Context) Param[T any](name string, fallback ...T) T {
	if ctx == nil {
		return core.Cast[T](nil, fallback...)
	}
	if ctx.params != nil || ctx.request != nil {
		var zero T
		if ptr, ok := any(&zero).(*string); ok {
			if ctx.params != nil {
				*ptr = ctx.params[name]
			} else {
				*ptr = ctx.request.PathValue(name)
			}
			return zero
		}
	}
	if ctx.params != nil {
		return core.Cast[T](ctx.params[name], fallback...)
	}
	if ctx.request != nil {
		return core.Cast[T](ctx.request.PathValue(name), fallback...)
	}
	return core.Cast[T](nil, fallback...)
}

func (ctx *Context) cachedQuery() url.Values {
	if ctx.queryParsed {
		return ctx.queryValues
	}
	ctx.queryParsed = true
	if ctx.request == nil || ctx.request.URL == nil || ctx.request.URL.RawQuery == "" {
		return nil
	}
	ctx.queryValues = ctx.request.URL.Query()
	return ctx.queryValues
}

// QueryValues returns all query values without exposing the cached slice.
func (ctx *Context) QueryValues(name string) []string {
	if ctx == nil {
		return nil
	}
	return append([]string(nil), ctx.cachedQuery()[name]...)
}

// Query returns a query value cast to T.
func (ctx *Context) Query[T any](name string, fallback ...T) T {
	if ctx == nil || ctx.request == nil {
		return core.Cast[T](nil, fallback...)
	}
	return core.Cast[T](ctx.cachedQuery().Get(name), fallback...)
}

// Header returns a request header cast to T.
func (ctx *Context) Header[T any](name string, fallback ...T) T {
	if ctx == nil || ctx.request == nil {
		return core.Cast[T](nil, fallback...)
	}
	return core.Cast[T](ctx.request.Header.Get(name), fallback...)
}

// Cookie returns a cookie value cast to T.
func (ctx *Context) Cookie[T any](name string, fallback ...T) T {
	if ctx == nil || ctx.request == nil {
		return core.Cast[T](nil, fallback...)
	}
	cookie, err := ctx.request.Cookie(name)
	if err != nil {
		return core.Cast[T](nil, fallback...)
	}
	return core.Cast[T](cookie.Value, fallback...)
}

// CookieValue returns a raw cookie value.
func (ctx *Context) CookieValue(name string) (string, bool) {
	if ctx.request == nil {
		return "", false
	}
	cookie, err := ctx.request.Cookie(name)
	if err != nil {
		return "", false
	}
	return cookie.Value, true
}

// Form returns a form value cast to T.
func (ctx *Context) Form[T any](name string, fallback ...T) T {
	if ctx == nil || ctx.request == nil {
		return core.Cast[T](nil, fallback...)
	}
	if err := ctx.request.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
		return core.Cast[T](nil, fallback...)
	}
	return core.Cast[T](ctx.request.FormValue(name), fallback...)
}

// File returns the first uploaded file for a form field.
func (ctx *Context) File(name string) (*multipart.FileHeader, bool) {
	if ctx.request == nil {
		return nil, false
	}
	if err := ctx.request.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
		return nil, false
	}
	if ctx.request.MultipartForm == nil || ctx.request.MultipartForm.File == nil {
		return nil, false
	}
	files := ctx.request.MultipartForm.File[name]
	if len(files) == 0 {
		return nil, false
	}
	return files[0], true
}

// Error creates a route-layer HTTP error.
func (ctx *Context) Error(status int, value any, params ...core.Map) error {
	err := &HTTPError{
		Status: status,
		Params: firstMap(params...),
	}
	switch typed := value.(type) {
	case nil:
		err.Message = http.StatusText(err.ErrorStatus())
	case string:
		err.Message = typed
	case error:
		err.Cause = typed
		if err.Status <= 0 {
			err.Status = errorStatus(typed)
		}
		err.Message = errorMessage(typed)
		if err.Params == nil {
			err.Params = errorParams(typed)
		}
		err.Code = explicitErrorCode(typed)
	default:
		err.Message = fmt.Sprint(typed)
	}
	if err.ErrorStatus() >= http.StatusInternalServerError {
		err.frames = captureFrames(1)
	}
	return err
}

func captureFrames(skip int) []runtime.Frame {
	const maxDepth = 32
	pcs := make([]uintptr, maxDepth)
	n := runtime.Callers(skip+2, pcs)
	if n == 0 {
		return nil
	}
	iterator := runtime.CallersFrames(pcs[:n])
	frames := make([]runtime.Frame, 0, n)
	for {
		frame, more := iterator.Next()
		if !strings.Contains(frame.Function, "github.com/duxweb/runa/route.captureFrames") {
			frames = append(frames, frame)
		}
		if !more {
			break
		}
	}
	return frames
}

// Locals gets or sets request-local data.
func (ctx *Context) Locals(key string, value ...any) any {
	s := ctx.ensureScope()
	if len(value) > 0 {
		s.Set(key, value[0])
	}
	return s.Get(key)
}

// Status sets the response status for the next response write.
func (ctx *Context) Status(code int) *Context {
	ctx.status = code
	return ctx
}

// StatusCode returns the pending or route default success status.
func (ctx *Context) StatusCode(fallback ...int) int {
	if ctx.status > 0 {
		return ctx.status
	}
	if ctx.route != nil && ctx.route.SuccessStatus > 0 {
		return ctx.route.SuccessStatus
	}
	if len(fallback) > 0 && fallback[0] > 0 {
		return fallback[0]
	}
	return http.StatusOK
}

// Set sets a response header.
func (ctx *Context) Set(name string, value string) *Context {
	ctx.writer.Header().Set(name, value)
	return ctx
}

// Type sets the response content type.
func (ctx *Context) Type(contentType string) *Context {
	if resolved := resolveContentType(contentType); resolved != "" {
		ctx.Set("Content-Type", resolved)
	}
	return ctx
}

// SendStatus writes an empty response with status.
func (ctx *Context) SendStatus(code int) error {
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	ctx.writer.WriteHeader(code)
	return nil
}

// Send writes a bytes response using the pending status.
func (ctx *Context) Send(body []byte) error {
	return ctx.write(body, core.MIMEOctetStream)
}

// Text writes a plain text response using the pending status.
func (ctx *Context) Text(body string) error {
	return ctx.writeString(body, core.MIMETextPlain)
}

// HTML writes an HTML response using the pending status.
func (ctx *Context) HTML(body string) error {
	return ctx.writeString(body, core.MIMETextHTML)
}

// Render renders a template response.
func (ctx *Context) Render(name string, data any, views ...string) error {
	renderer := ctx.Service[Renderer]()
	if renderer == nil {
		return fmt.Errorf("route renderer is not configured")
	}
	domain := ""
	if len(views) > 0 && views[0] != "" {
		domain = views[0]
	} else if ctx.viewDomain != "" {
		domain = ctx.viewDomain
	} else if ctx.route != nil && ctx.route.ViewDomainName != "" {
		domain = ctx.route.ViewDomainName
	}
	body, err := renderer.RenderString(ctx, domain, name, data)
	if err != nil {
		return err
	}
	return ctx.HTML(body)
}

// Asset returns a public asset URL.
func (ctx *Context) Asset(path string, domains ...string) string {
	assets := ctx.Service[AssetResolver]()
	if assets == nil {
		return path
	}
	domain := ""
	if len(domains) > 0 {
		domain = domains[0]
	}
	return assets.URL(domain, path)
}

// Blob writes bytes with an explicit content type using the pending status.
func (ctx *Context) Blob(contentType string, body []byte) error {
	return ctx.Type(contentType).Send(body)
}

// SendStream writes a stream response using the pending status.
func (ctx *Context) SendStream(reader io.Reader, contentType ...string) error {
	if len(contentType) > 0 {
		ctx.Type(contentType[0])
	}
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	ctx.ensureContentType("")
	ctx.writer.WriteHeader(ctx.StatusCode(http.StatusOK))
	_, err := io.Copy(ctx.writer, reader)
	return err
}

// SendFile writes a file response.
func (ctx *Context) SendFile(path string) error {
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	http.ServeFile(ctx.writer, ctx.request, path)
	return nil
}

var responseBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 512))
	},
}

func getResponseBuf() *bytes.Buffer {
	buf := responseBufPool.Get().(*bytes.Buffer)
	buf.Reset()
	return buf
}

func putResponseBuf(buf *bytes.Buffer) {
	if buf.Cap() > 64*1024 {
		return
	}
	buf.Reset()
	responseBufPool.Put(buf)
}

type pooledJSONBuf struct {
	buf bytes.Buffer
	enc *json.Encoder
}

var jsonBufPool = sync.Pool{
	New: func() any {
		item := &pooledJSONBuf{}
		item.buf.Grow(512)
		item.enc = json.NewEncoder(&item.buf)
		return item
	},
}

func getJSONBuf() *pooledJSONBuf {
	item := jsonBufPool.Get().(*pooledJSONBuf)
	item.buf.Reset()
	return item
}

func putJSONBuf(item *pooledJSONBuf) {
	if item.buf.Cap() > 64*1024 {
		return
	}
	item.buf.Reset()
	jsonBufPool.Put(item)
}

var (
	mimeJSONHeader = []string{core.MIMEApplicationJSON}[:1:1]
	mimeTextHeader = []string{core.MIMETextPlain}[:1:1]
	mimeHTMLHeader = []string{core.MIMETextHTML}[:1:1]
	mimeXMLHeader  = []string{core.MIMEApplicationXML}[:1:1]
	mimeBinHeader  = []string{core.MIMEOctetStream}[:1:1]
)

// JSON writes a JSON response using the pending status.
func (ctx *Context) JSON(body any) error {
	if ctx.route != nil && !ctx.route.RawResponse && ctx.route.EnvelopeDef != nil {
		wrapped, err := ctx.route.EnvelopeDef.Wrap(ctx, body)
		if err != nil {
			return err
		}
		body = wrapped
	}
	item := getJSONBuf()
	if err := item.enc.Encode(body); err != nil {
		return err
	}
	if len(ctx.savers) > 0 {
		if err := ctx.saveSessions(); err != nil {
			putJSONBuf(item)
			return err
		}
	}
	ctx.ensureContentType(core.MIMEApplicationJSON)
	ctx.writer.WriteHeader(ctx.StatusCode(http.StatusOK))
	_, err := ctx.writer.Write(item.buf.Bytes())
	putJSONBuf(item)
	return err
}

// XML writes an XML response using the pending status.
func (ctx *Context) XML(body any) error {
	if ctx.route != nil && !ctx.route.RawResponse && ctx.route.EnvelopeDef != nil {
		wrapped, err := ctx.route.EnvelopeDef.Wrap(ctx, body)
		if err != nil {
			return err
		}
		body = wrapped
	}
	buf := getResponseBuf()
	defer putResponseBuf(buf)
	if err := xml.NewEncoder(buf).Encode(body); err != nil {
		return err
	}
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	ctx.ensureContentType(core.MIMEApplicationXML)
	ctx.writer.WriteHeader(ctx.StatusCode(http.StatusOK))
	_, err := ctx.writer.Write(buf.Bytes())
	return err
}

// Redirect redirects the request using the pending status or 302.
func (ctx *Context) Redirect(url string, status ...int) error {
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	code := http.StatusFound
	if len(status) > 0 && status[0] > 0 {
		code = status[0]
	} else if ctx.status > 0 {
		code = ctx.status
	}
	http.Redirect(ctx.writer, ctx.request, url, code)
	return nil
}

func (ctx *Context) write(body []byte, defaultContentType string) error {
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	ctx.ensureContentType(defaultContentType)
	ctx.writer.WriteHeader(ctx.StatusCode(http.StatusOK))
	_, err := ctx.writer.Write(body)
	return err
}

func (ctx *Context) writeString(body string, defaultContentType string) error {
	if err := ctx.saveSessions(); err != nil {
		return err
	}
	ctx.ensureContentType(defaultContentType)
	ctx.writer.WriteHeader(ctx.StatusCode(http.StatusOK))
	_, err := io.WriteString(ctx.writer, body)
	return err
}

func (ctx *Context) saveSessions() error {
	for _, saver := range ctx.savers {
		if err := saver(ctx.Context()); err != nil {
			return err
		}
	}
	return nil
}

func (ctx *Context) ensureContentType(contentType string) {
	if contentType == "" {
		return
	}
	h := ctx.writer.Header()
	if len(h["Content-Type"]) > 0 && h["Content-Type"][0] != "" {
		return
	}
	switch contentType {
	case core.MIMEApplicationJSON:
		h["Content-Type"] = mimeJSONHeader
	case core.MIMETextPlain:
		h["Content-Type"] = mimeTextHeader
	case core.MIMETextHTML:
		h["Content-Type"] = mimeHTMLHeader
	case core.MIMEApplicationXML:
		h["Content-Type"] = mimeXMLHeader
	case core.MIMEOctetStream:
		h["Content-Type"] = mimeBinHeader
	default:
		ctx.Type(contentType)
	}
}

func resolveContentType(contentType string) string {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" {
		return ""
	}
	normalized := strings.ToLower(contentType)
	switch normalized {
	case "text", "txt":
		return core.MIMETextPlain
	case "html", "htm":
		return core.MIMETextHTML
	case "json":
		return core.MIMEApplicationJSON
	case "xml":
		return core.MIMEApplicationXML
	case "bin", "binary", "bytes", "octet", "octet-stream":
		return core.MIMEOctetStream
	case "form":
		return core.MIMEFormURLEncoded
	case "multipart":
		return core.MIMEMultipartForm
	}
	if strings.Contains(contentType, "/") {
		return contentType
	}
	extension := contentType
	if !strings.HasPrefix(extension, ".") {
		extension = "." + extension
	}
	if value := mime.TypeByExtension(extension); value != "" {
		return value
	}
	return contentType
}

func firstScope(scopes ...*scope.Scope) *scope.Scope {
	if len(scopes) == 0 {
		return nil
	}
	return scopes[0]
}

func firstMap(items ...core.Map) core.Map {
	if len(items) == 0 {
		return nil
	}
	return items[0]
}

func pickName(defaultName string, values ...string) string {
	if len(values) > 0 && values[0] != "" {
		return values[0]
	}
	return defaultName
}
