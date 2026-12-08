package openai

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/runa/ai"
)

func TestResponsesDriverStreamAndGenerate(t *testing.T) {
	var seenPath string
	var seenAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		seenAuth = r.Header.Get("Authorization")
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if stream, _ := req["stream"].(bool); stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "event: response.reasoning_summary_text.delta\ndata: {\"type\":\"response.reasoning_summary_text.delta\",\"delta\":\"thinking...\"}\n\n")
			fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"Hello \"}\n\n")
			fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"world\"}\n\n")
			fmt.Fprint(w, "event: response.output_item.added\ndata: {\"type\":\"response.output_item.added\",\"output_index\":1,\"item\":{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"lookup\",\"arguments\":\"\"}}\n\n")
			fmt.Fprint(w, "event: response.function_call_arguments.delta\ndata: {\"type\":\"response.function_call_arguments.delta\",\"output_index\":1,\"delta\":\"{\\\"q\\\":\\\"hi\\\"}\"}\n\n")
			fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15}}}\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Sync reply"}]}],"usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}`)
	}))
	defer server.Close()

	model, err := (ResponsesDriver{}).NewChatModel(context.Background(), ai.ModelConfig{
		Protocol: "openai-responses",
		Model:    "gpt-5.2-codex",
		APIKey:   "sk-test",
		BaseURL:  server.URL + "/v1",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Stream test
	sr, err := model.Stream(context.Background(), []*schema.Message{
		schema.SystemMessage("Be helpful"),
		schema.UserMessage("Hi"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()

	var text, reason, toolName, toolArgs string
	var promptTokens, compTokens int
	for {
		chunk, recvErr := sr.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			t.Fatal(recvErr)
		}
		text += chunk.Content
		reason += chunk.ReasoningContent
		for _, tc := range chunk.ToolCalls {
			if tc.Function.Name != "" {
				toolName = tc.Function.Name
			}
			toolArgs += tc.Function.Arguments
		}
		if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
			promptTokens = chunk.ResponseMeta.Usage.PromptTokens
			compTokens = chunk.ResponseMeta.Usage.CompletionTokens
		}
	}
	if seenPath != "/v1/responses" || seenAuth != "Bearer sk-test" {
		t.Fatalf("path=%q auth=%q", seenPath, seenAuth)
	}
	if text != "Hello world" || reason != "thinking..." || toolName != "lookup" || toolArgs != `{"q":"hi"}` || promptTokens != 10 || compTokens != 5 {
		t.Fatalf("unexpected stream output: text=%q reason=%q tool=%s(%s) tokens=%d/%d", text, reason, toolName, toolArgs, promptTokens, compTokens)
	}

	// Generate test
	reply, err := model.Generate(context.Background(), []*schema.Message{schema.UserMessage("Hi")})
	if err != nil {
		t.Fatal(err)
	}
	if reply.Content != "Sync reply" || reply.ResponseMeta == nil || reply.ResponseMeta.Usage == nil || reply.ResponseMeta.Usage.TotalTokens != 6 {
		t.Fatalf("unexpected generate reply: %#v", reply)
	}

	// Error status test
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":{"message":"invalid model"}}`)
	}))
	defer errSrv.Close()
	errModel, _ := (ResponsesDriver{}).NewChatModel(context.Background(), ai.ModelConfig{Model: "bad", BaseURL: errSrv.URL + "/v1"})
	if _, err := errModel.Stream(context.Background(), []*schema.Message{schema.UserMessage("hi")}); err == nil || !strings.Contains(err.Error(), "invalid model") {
		t.Fatalf("expected upstream error, got %v", err)
	}
}

func TestResponsesDriverSurfacesMalformedSSEJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": keepalive\n\n")
		fmt.Fprint(w, "event: response.output_text.delta\ndata: {not-valid-json\n\n")
	}))
	defer server.Close()

	model, err := (ResponsesDriver{}).NewChatModel(context.Background(), ai.ModelConfig{
		Protocol: "openai-responses",
		Model:    "gpt-5.2-codex",
		APIKey:   "sk-test",
		BaseURL:  server.URL + "/v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sr, err := model.Stream(context.Background(), []*schema.Message{schema.UserMessage("Hi")})
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()

	_, recvErr := sr.Recv()
	if recvErr == nil || !strings.Contains(recvErr.Error(), "invalid sse json") {
		t.Fatalf("expected malformed sse json error, got %v", recvErr)
	}
}

func TestResponsesDriverAllowsKeepaliveAndDone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": keepalive\n\n")
		fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	model, err := (ResponsesDriver{}).NewChatModel(context.Background(), ai.ModelConfig{
		Protocol: "openai-responses",
		Model:    "gpt-5.2-codex",
		APIKey:   "sk-test",
		BaseURL:  server.URL + "/v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	sr, err := model.Stream(context.Background(), []*schema.Message{schema.UserMessage("Hi")})
	if err != nil {
		t.Fatal(err)
	}
	defer sr.Close()

	chunk, recvErr := sr.Recv()
	if recvErr != nil || chunk.Content != "ok" {
		t.Fatalf("chunk=%#v err=%v", chunk, recvErr)
	}
	if _, eof := sr.Recv(); eof != io.EOF {
		t.Fatalf("expected EOF after [DONE], got %v", eof)
	}
}
