package openai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/schema"
)

func TestResponsesStopsAtTerminalFrame(t *testing.T) {
	for _, frame := range []string{"[DONE]", `{"type":"response.completed"}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, "data: %s\n\n", frame)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		m := responsesChatModel{client: server.Client(), baseURL: server.URL, model: "test"}
		stream, err := m.Stream(ctx, nil)
		if err != nil {
			cancel()
			server.Close()
			t.Fatal(err)
		}
		_, err = stream.Recv()
		if err == nil {
			_, err = stream.Recv()
		}
		if !errors.Is(err, io.EOF) || ctx.Err() != nil {
			t.Errorf("stream waited beyond terminal frame %q: %v", frame, err)
		}
		stream.Close()
		cancel()
		server.Close()
	}
}

func TestResponsesReportsTruncation(t *testing.T) {
	reader, writer := schema.Pipe[*schema.Message](3)
	defer reader.Close()
	streamResponsesSSE(strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"partial\"}\n\n"), writer)
	writer.Close()
	if _, err := reader.Recv(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.Recv(); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated response: %v", err)
	}
}

type responseTransport func(*http.Request) (*http.Response, error)

func (rt responseTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestResponsesCancellationReleasesBlockedSender(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	input, source := io.Pipe()
	defer source.Close()
	m := responsesChatModel{baseURL: "https://example.test", model: "test", client: &http.Client{Transport: responseTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: input, Header: make(http.Header)}, nil
	})}}
	stream, err := m.Stream(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	// Write one frame at a time so the last read cannot run until the pipe
	// contains all sixteen unconsumed messages.
	for range 17 {
		if _, err := io.WriteString(source, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"x\"}\n\n"); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	done := make(chan error, 1)
	go func() { _, err := source.Write([]byte("unused")); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("HTTP body stayed open after cancellation")
	}
	for {
		_, err := stream.Recv()
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			break
		}
	}
}

func TestResponsesRetainsTerminalFailure(t *testing.T) {
	reader, writer := schema.Pipe[*schema.Message](3)
	defer reader.Close()
	streamResponsesSSE(strings.NewReader("data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"message\":\"provider failed\"}}}\n\ndata: [DONE]\n\n"), writer)
	writer.Close()
	if _, err := reader.Recv(); err == nil || !strings.Contains(err.Error(), "provider failed") {
		t.Fatal(err)
	}
}

func TestResponsesRejectsFailedStatusWithoutDetails(t *testing.T) {
	m := responsesChatModel{baseURL: "https://example.test", client: &http.Client{Transport: responseTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"incomplete"}`))}, nil
	})}}
	if _, err := m.Generate(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "incomplete") {
		t.Fatalf("incomplete generation: %v", err)
	}
}

func TestResponsesBindToolsDuringRequests(t *testing.T) {
	m := &responsesChatModel{model: "test"}
	tools := []*schema.ToolInfo{{Name: "lookup"}}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 100 {
			_ = m.BindTools(tools)
		}
	}()
	for range 100 {
		if _, err := m.buildRequest(nil, true); err != nil {
			t.Fatal(err)
		}
		if _, err := m.WithTools(nil); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}

type stalledResponse struct {
	*io.PipeReader
	entered chan struct{}
}

func (r stalledResponse) Read(p []byte) (int, error) {
	close(r.entered)
	return r.PipeReader.Read(p)
}

func TestResponsesCancellationInterruptsStalledBody(t *testing.T) {
	input, source := io.Pipe()
	defer source.Close()
	entered := make(chan struct{})
	m := responsesChatModel{baseURL: "https://example.test", client: &http.Client{Transport: responseTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: stalledResponse{input, entered}}, nil
	})}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := m.Stream(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	<-entered
	done := make(chan error, 1)
	go func() { _, err := stream.Recv(); done <- err }()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stalled body outlived cancellation")
	}
}
