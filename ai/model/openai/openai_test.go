package openai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/cloudwego/eino/components/embedding"
	"github.com/duxweb/runa/ai"
)

func TestEmbedderSendsConfiguredRequestAndPreservesInputOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/v1/embeddings" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("authorization = %q", request.Header.Get("Authorization"))
		}
		var input struct {
			Model string
			Input []string
		}
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if input.Model != "override-model" || len(input.Input) != 2 {
			t.Errorf("request input = %#v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"index":1,"embedding":[3,4]},{"index":0,"embedding":[1,2]}]}`))
	}))
	defer server.Close()
	embedder, err := (Driver{}).NewEmbedder(context.Background(), ai.ModelConfig{Model: "base-model", APIKey: "test-key", BaseURL: server.URL + "/v1"})
	if err != nil {
		t.Fatal(err)
	}
	values, err := embedder.EmbedStrings(context.Background(), []string{"first", "second"}, embedding.WithModel("override-model"))
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 2 || values[0][0] != 1 || values[1][0] != 3 {
		t.Fatalf("embeddings = %#v", values)
	}
}
