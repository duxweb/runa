package timeout

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/route"
)

// Config configures timeout middleware.
type Config struct {
	Next    func(*route.Context) bool
	Timeout time.Duration
	Message string
}

// New creates timeout middleware.
func New(configs ...Config) route.Middleware {
	config := firstConfig(configs...)
	return func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			if config.Next != nil && config.Next(ctx) {
				return next(ctx)
			}
			if isUpgrade(ctx.Request()) {
				return next(ctx)
			}
			originalRequest := ctx.Request()
			requestCtx, cancel := context.WithTimeout(originalRequest.Context(), config.Timeout)
			defer cancel()
			request := originalRequest.WithContext(requestCtx)

			original := ctx.Response()
			buffer := newTimeoutWriter(original)
			childCtx := ctx.Clone(buffer, request, nil)
			childScope := childCtx.Scope()

			var finishMu sync.Mutex
			handlerDone := false
			callerTimedOut := false
			done := make(chan error, 1)
			go func() {
				defer func() {
					if value := recover(); value != nil {
						done <- route.PanicError(value)
					}
					finishMu.Lock()
					handlerDone = true
					shouldClose := callerTimedOut
					finishMu.Unlock()
					if shouldClose {
						_ = childScope.Close()
					}
				}()
				done <- next(childCtx)
			}()

			select {
			case err := <-done:
				if parentScope := ctx.Scope(); parentScope != nil && childScope != nil {
					for key, value := range childScope.Locals() {
						parentScope.Set(key, value)
					}
					parentScope.OnClose(func(context.Context) error {
						return childScope.Close()
					})
				} else if childScope != nil {
					_ = childScope.Close()
				}
				if err != nil && !buffer.Written() {
					return err
				}
				if !buffer.finish() {
					return nil
				}
				return err
			case <-requestCtx.Done():
				finishMu.Lock()
				callerTimedOut = true
				alreadyDone := handlerDone
				finishMu.Unlock()
				if alreadyDone && childScope != nil {
					_ = childScope.Close()
				}
				if errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
					buffer.Timeout(config.Message)
					return nil
				}
				buffer.Close(requestCtx.Err())
				return requestCtx.Err()
			}
		}
	}
}

func firstConfig(configs ...Config) Config {
	config := Config{Timeout: 30 * time.Second, Message: "request timeout"}
	if len(configs) > 0 {
		provided := configs[0]
		if provided.Next != nil {
			config.Next = provided.Next
		}
		if provided.Timeout > 0 {
			config.Timeout = provided.Timeout
		}
		if provided.Message != "" {
			config.Message = provided.Message
		}
	}
	return config
}

func isUpgrade(request *http.Request) bool {
	if request == nil {
		return false
	}
	if strings.Contains(strings.ToLower(request.Header.Get("Connection")), "upgrade") {
		return true
	}
	return request.Header.Get("Upgrade") != ""
}

type timeoutWriter struct {
	writer   http.ResponseWriter
	header   http.Header
	status   int
	closed   bool
	closeErr error
	written  bool
	mu       sync.Mutex
}

func newTimeoutWriter(writer http.ResponseWriter) *timeoutWriter {
	return &timeoutWriter{
		writer: writer,
		header: make(http.Header),
	}
}

func (writer *timeoutWriter) Header() http.Header {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed || writer.written {
		return make(http.Header)
	}
	return writer.header
}

func (writer *timeoutWriter) Write(body []byte) (int, error) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed {
		if writer.closeErr != nil {
			return 0, writer.closeErr
		}
		return 0, http.ErrHandlerTimeout
	}
	if writer.status == 0 {
		writer.status = http.StatusOK
	}
	if !writer.written {
		writer.writeHeaderLocked(writer.status)
	}
	return writer.writer.Write(body)
}

func (writer *timeoutWriter) WriteHeader(status int) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed || writer.written {
		return
	}
	writer.status = status
	writer.writeHeaderLocked(status)
}

// Flush implements http.Flusher so streaming responses (e.g. SSE) work behind timeout middleware.
func (writer *timeoutWriter) Flush() {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed {
		return
	}
	if !writer.written {
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		writer.writeHeaderLocked(status)
	}
	_ = http.NewResponseController(writer.writer).Flush()
}

// Unwrap exposes the underlying ResponseWriter while the request is still active.
func (writer *timeoutWriter) Unwrap() http.ResponseWriter {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed {
		return nil
	}
	return writer.writer
}

func (writer *timeoutWriter) finish() bool {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed {
		return false
	}
	writer.closed = true
	if !writer.written {
		status := writer.status
		if status == 0 {
			status = http.StatusOK
		}
		writer.writeHeaderLocked(status)
	}
	return true
}

func (writer *timeoutWriter) Written() bool {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	return writer.written
}

func (writer *timeoutWriter) Timeout(message string) {
	writer.mu.Lock()
	defer writer.mu.Unlock()
	if writer.closed {
		return
	}
	writer.closed = true
	writer.closeErr = http.ErrHandlerTimeout
	writer.header = make(http.Header)
	if writer.written {
		return
	}
	writer.writer.Header().Set("Content-Type", core.MIMETextPlain)
	writer.writer.WriteHeader(http.StatusGatewayTimeout)
	_, _ = writer.writer.Write([]byte(message))
	writer.written = true
}

func (writer *timeoutWriter) Close(err error) {
	writer.mu.Lock()
	if !writer.closed {
		writer.closed = true
		if err != nil {
			writer.closeErr = err
		} else {
			writer.closeErr = http.ErrHandlerTimeout
		}
		writer.header = make(http.Header)
	}
	writer.mu.Unlock()
}

func (writer *timeoutWriter) writeHeaderLocked(status int) {
	headers := writer.header
	writer.header = make(http.Header)
	dst := writer.writer.Header()
	for key, values := range headers {
		for _, value := range values {
			dst.Add(key, value)
		}
	}
	writer.writer.WriteHeader(status)
	writer.written = true
}
