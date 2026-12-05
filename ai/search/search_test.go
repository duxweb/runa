package search_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/duxweb/runa/ai/search"
)

func TestRegistryAndBuiltinDrivers(t *testing.T) {
	reg := search.NewRegistry()
	for _, d := range search.BuiltinDrivers() {
		if err := reg.Register(d); err != nil {
			t.Fatalf("register %s: %v", d.Name(), err)
		}
	}
	if err := reg.Register(search.DuckDuckGoDriver{}); !errors.Is(err, search.ErrDuplicate) {
		t.Fatalf("expected ErrDuplicate, got %v", err)
	}
	metas := reg.Metas()
	if len(metas) != 9 {
		t.Fatalf("expected 9 builtin drivers, got %d", len(metas))
	}
	// Free drivers are ordered first.
	if !metas[0].Free || !metas[1].Free || !metas[2].Free {
		t.Fatalf("expected first 3 drivers to be free, got %+v", metas[:3])
	}
	if _, err := reg.Search(context.Background(), search.Config{Driver: "missing"}, search.Request{Query: "go"}); !errors.Is(err, search.ErrDriverNotFound) {
		t.Fatalf("expected ErrDriverNotFound, got %v", err)
	}

	// Test every built-in driver against a local mock HTTP server.
	cases := []struct {
		driver  string
		apiKey  string
		handler http.HandlerFunc
		wantURL string
		wantAns string
	}{
		{
			driver: "duckduckgo",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`<div class="result"><a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2F">The Go Language</a><a class="result__snippet">Build simple, secure software.</a></div>`))
			},
			wantURL: "https://go.dev/",
		},
		{
			driver: "wikipedia",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"query": map[string]any{
						"search": []map[string]any{{"title": "Go (programming language)", "pageid": 1, "snippet": "<span>Go</span> is a language"}},
					},
				})
			},
			wantURL: "https://en.wikipedia.org/wiki/Go_%28programming_language%29",
		},
		{
			driver: "searxng",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{{"title": "SearXNG Hit", "url": "https://searx.example/1", "content": "Snippet", "engine": "google"}},
				})
			},
			wantURL: "https://searx.example/1",
		},
		{
			driver: "tavily",
			apiKey: "tvly-key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"answer":  "Go is fast",
					"results": []map[string]any{{"title": "Tavily Hit", "url": "https://tavily.example/1", "content": "Summary"}},
				})
			},
			wantURL: "https://tavily.example/1",
			wantAns: "Go is fast",
		},
		{
			driver: "bocha",
			apiKey: "bocha-key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer bocha-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"data": map[string]any{"webPages": map[string]any{"value": []map[string]any{{"name": "Bocha Hit", "url": "https://bocha.example/1", "snippet": "中文摘要"}}}},
				})
			},
			wantURL: "https://bocha.example/1",
		},
		{
			driver: "exa",
			apiKey: "exa-key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("x-api-key") != "exa-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{{"title": "Exa Hit", "url": "https://exa.example/1", "text": "Neural excerpt"}},
				})
			},
			wantURL: "https://exa.example/1",
		},
		{
			driver: "bing",
			apiKey: "bing-key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Ocp-Apim-Subscription-Key") != "bing-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"webPages": map[string]any{"value": []map[string]any{{"name": "Bing Hit", "url": "https://bing.example/1", "snippet": "Bing snippet"}}},
				})
			},
			wantURL: "https://bing.example/1",
		},
		{
			driver: "brave",
			apiKey: "brave-key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-Subscription-Token") != "brave-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"web": map[string]any{"results": []map[string]any{{"title": "Brave Hit", "url": "https://brave.example/1", "description": "Brave desc"}}},
				})
			},
			wantURL: "https://brave.example/1",
		},
		{
			driver: "serper",
			apiKey: "serper-key",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("X-API-KEY") != "serper-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"organic": []map[string]any{{"title": "Serper Hit", "link": "https://serper.example/1", "snippet": "Google snippet"}},
				})
			},
			wantURL: "https://serper.example/1",
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			resp, err := reg.Search(context.Background(), search.Config{
				Driver:  tc.driver,
				APIKey:  tc.apiKey,
				BaseURL: srv.URL,
			}, search.Request{Query: "golang", MaxResults: 3})
			if err != nil {
				t.Fatalf("%s search failed: %v", tc.driver, err)
			}
			if len(resp.Results) != 1 || resp.Results[0].URL != tc.wantURL {
				t.Fatalf("%s unexpected results: %+v", tc.driver, resp.Results)
			}
			if tc.wantAns != "" && resp.Answer != tc.wantAns {
				t.Fatalf("%s answer = %q, want %q", tc.driver, resp.Answer, tc.wantAns)
			}
		})
	}
}
