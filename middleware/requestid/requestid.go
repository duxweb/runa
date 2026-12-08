package requestid

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"strings"
	"sync/atomic"
	"unicode"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/route"
)

const defaultHeader = "X-Request-Id"
const maxRequestIDLength = 128

var (
	processPrefix   [8]byte
	idCounter       uint64
	fallbackCounter uint64
)

func init() {
	if _, err := rand.Read(processPrefix[:]); err != nil {
		binary.BigEndian.PutUint64(processPrefix[:], uint64(core.Now().UnixNano()))
	}
}

// Config configures request id middleware.
type Config struct {
	Next      func(*route.Context) bool
	Header    string
	Generator func() string
}

// New creates request id middleware.
func New(configs ...Config) route.Middleware {
	config := firstConfig(configs...)
	headerKey := http.CanonicalHeaderKey(config.Header)
	return func(next route.Handler) route.Handler {
		return func(ctx *route.Context) error {
			if config.Next != nil && config.Next(ctx) {
				return next(ctx)
			}
			var raw string
			if req := ctx.Request(); req != nil && len(req.Header) > 0 {
				if vals := req.Header[headerKey]; len(vals) > 0 {
					raw = vals[0]
				}
			}
			id := cleanID(raw)
			if id == "" {
				id = cleanID(config.Generator())
			}
			if id == "" {
				id = fallbackID()
			}
			ctx.SetRequestID(id)
			ctx.Response().Header()[headerKey] = []string{id}
			return next(ctx)
		}
	}
}

func firstConfig(configs ...Config) Config {
	config := Config{
		Header:    defaultHeader,
		Generator: generate,
	}
	if len(configs) > 0 {
		provided := configs[0]
		if provided.Next != nil {
			config.Next = provided.Next
		}
		if provided.Header != "" {
			config.Header = provided.Header
		}
		if provided.Generator != nil {
			config.Generator = provided.Generator
		}
	}
	return config
}

func generate() string {
	var raw [16]byte
	copy(raw[:8], processPrefix[:])
	binary.BigEndian.PutUint64(raw[8:], atomic.AddUint64(&idCounter, 1))
	var dst [32]byte
	hex.Encode(dst[:], raw[:])
	return string(dst[:])
}

func cleanID(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxRequestIDLength {
		return ""
	}
	for _, r := range value {
		if r < 0x21 || r > 0x7e || unicode.IsControl(r) {
			return ""
		}
	}
	return value
}

func fallbackID() string {
	var buf [16]byte
	now := uint64(core.Now().UnixNano())
	seq := atomic.AddUint64(&fallbackCounter, 1)
	for i := 0; i < 8; i++ {
		buf[i] = byte(now >> (56 - i*8))
		buf[i+8] = byte(seq >> (56 - i*8))
	}
	return hex.EncodeToString(buf[:])
}
