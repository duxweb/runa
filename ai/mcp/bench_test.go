package mcp

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/duxweb/runa/ai/tool"
)

type benchToolInput struct {
	Query  string `json:"query"`
	Limit  int    `json:"limit,omitempty"`
	Active bool   `json:"active,omitempty"`
}

type benchToolOutput struct {
	Count int `json:"count"`
}

func BenchmarkMCPNewServer50Tools(b *testing.B) {
	registry := tool.NewRegistry()
	for i := 0; i < 50; i++ {
		name := fmt.Sprintf("bench.tool_%02d", i)
		err := registry.Register(tool.Define[benchToolInput, benchToolOutput]{
			Name:        name,
			Description: "Benchmark tool " + name,
			Permission:  "bench.read",
			Risk:        tool.Read,
			Handler: func(ctx context.Context, input benchToolInput) (benchToolOutput, error) {
				return benchToolOutput{Count: input.Limit}, nil
			},
		})
		if err != nil {
			b.Fatal(err)
		}
	}
	handler, err := NewHandler(Config{
		Tools: registry,
		Resolve: func(ctx context.Context, r *http.Request) (Identity, error) {
			return Identity{AdminID: "1", Can: func(string) bool { return true }}, nil
		},
	})
	if err != nil {
		b.Fatal(err)
	}
	identity := Identity{AdminID: "1", Can: func(string) bool { return true }, AllowWrite: true}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		srv := handler.newServer(identity)
		if srv == nil {
			b.Fatal("nil server")
		}
	}
}
