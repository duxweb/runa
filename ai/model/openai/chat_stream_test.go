package openai

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/duxweb/runa/ai"
	"github.com/duxweb/runa/core"
)

func TestChatTerminalFrames(t *testing.T) {
	const partial = "data: {\"choices\":[{\"delta\":{\"content\":\"first\"},\"finish_reason\":null}]}\r\n"
	for _, tc := range []struct {
		name, tail string
		complete   bool
	}{
		{"done", "data:[DONE]\r\n\r\n", true},
		{"no_final_newline", "data: [DONE]", true},
		{"finish_only", `data: {"choices":[{"finish_reason" : "stop"}]}`, true},
		{"tool_and_usage", "data: {\"choices\":[{\"finish_reason\":\"tool_calls\"}]}\ndata: {\"choices\":[],\"usage\":{}}\n", true},
		{"clean_eof", "", false},
		{"empty_finish", `data: {"choices":[{"finish_reason":" "}]}`, false},
		{"string_null", `data: {"choices":[{"finish_reason":"null"}]}`, false},
		{"comment", ": data: [DONE]\n", false},
		{"nested_field", `data: {"choices":[{"delta":{"finish_reason":"stop"}}]}`, false},
		{"content", `data: {"choices":[{"delta":{"content":"[DONE]"}}]}`, false},
		{"broken_json", `data: {"choices":[{"finish_reason":"stop"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wire := partial + tc.tail
			for _, size := range []int{1, 11, 4096} {
				reader := iotest.DataErrReader(strings.NewReader(wire))
				body := &checkedChatBody{ReadCloser: io.NopCloser(reader)}
				// A single byte leaves no spare room when the final Read carries EOF.
				var out strings.Builder
				_, err := io.CopyBuffer(&out, body, make([]byte, size))
				if !tc.complete {
					if !errors.Is(err, io.ErrUnexpectedEOF) {
						t.Fatalf("missing terminal marker: %v", err)
					}
					continue
				}
				want := wire
				if !strings.HasSuffix(want, "\n") {
					want += "\n"
				}
				if err != nil || out.String() != want {
					t.Fatalf("unexpected forwarded stream %q, error %v", out.String(), err)
				}
			}
		})
	}
}

func TestChatStreamLineLimitAndReadErrors(t *testing.T) {
	for _, extra := range []int{0, 1} {
		wire := ":" + strings.Repeat("x", maxChatLine-1+extra) + "\ndata: [DONE]\n"
		body := &checkedChatBody{ReadCloser: io.NopCloser(strings.NewReader(wire))}
		_, err := io.Copy(io.Discard, body)
		if extra == 0 && err != nil || extra == 1 && !errors.Is(err, core.ErrTooLarge) {
			t.Fatalf("line size %d: %v", maxChatLine+extra, err)
		}
	}
	for _, want := range []error{context.Canceled, context.DeadlineExceeded, io.ErrClosedPipe} {
		body := &checkedChatBody{ReadCloser: io.NopCloser(iotest.ErrReader(want))}
		if _, err := io.Copy(io.Discard, body); !errors.Is(err, want) {
			t.Fatalf("read error %v, want %v", err, want)
		}
	}
}

func TestChatStreamTransportScope(t *testing.T) {
	const endpoint = "/v1/chat/completions"
	for _, tc := range []struct {
		path, accept, media string
		status              int
		check               bool
	}{
		{endpoint, "text/event-stream", "text/event-stream; charset=utf-8", 200, true},
		{endpoint, "text/event-stream", "", 200, true},
		{endpoint, "text/event-stream", "text/plain; charset=utf-8", 200, true},
		{endpoint, "text/event-stream", "application/json", 200, false},
		{endpoint, "application/json", "text/event-stream", 200, false},
		{"/v1/responses", "text/event-stream", "text/event-stream", 200, false},
		{endpoint, "text/event-stream", "text/event-stream", 429, false},
	} {
		rt := chatStreamTransport{base: responseTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": {tc.media}}, Body: io.NopCloser(strings.NewReader("data: {}\n"))}, nil
		})}
		req := httptest.NewRequest(http.MethodPost, tc.path, nil)
		req.Header.Set("Accept", tc.accept)
		res, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if tc.check && !errors.Is(err, io.ErrUnexpectedEOF) || !tc.check && err != nil {
			t.Fatalf("scope %+v: %v", tc, err)
		}
	}
}

func TestChatDriverReadsFirstLineBeforeEOF(t *testing.T) {
	for _, tc := range []struct {
		name string
		end  string
		want error
	}{
		{"truncated", "", io.ErrUnexpectedEOF},
		{"finish_without_marker", `data: {"choices":[{"index":0,"delta":{"content":"!"},"finish_reason":"stop"}]}`, nil},
		{"marker_without_finish", "data: [DONE]\n", nil},
		{"cancel", "", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = nil
				_, _ = io.WriteString(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"first\"}}]}\r\n")
				w.(http.Flusher).Flush()
				select {
				case <-release:
					_, _ = io.WriteString(w, tc.end)
				case <-r.Context().Done():
				case <-ctx.Done():
				}
			}))
			defer server.Close()
			defer cancel()
			m, err := (Driver{}).NewChatModel(ctx, ai.ModelConfig{Model: "test", BaseURL: server.URL + "/v1", APIKey: "local"})
			if err != nil {
				t.Fatal(err)
			}
			stream, err := m.Stream(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer stream.Close()
			first, err := stream.Recv()
			if err != nil || first == nil || first.Content != "first" {
				t.Fatalf("first line: %v", err)
			}
			if tc.name == "cancel" {
				cancel()
			} else {
				close(release)
			}
			var rest string
			for {
				part, err := stream.Recv()
				if err != nil {
					if tc.want != nil && !errors.Is(err, tc.want) || tc.want == nil && !errors.Is(err, io.EOF) {
						t.Fatalf("terminal error %v, want %v", err, tc.want)
					}
					break
				}
				rest += part.Content
			}
			if tc.name == "finish_without_marker" && rest != "!" {
				t.Fatal("final content was discarded")
			}
		})
	}
}
