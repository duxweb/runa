package uistream

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

type unwrapOnlyWriter struct {
	writer http.ResponseWriter
}

func (w *unwrapOnlyWriter) Header() http.Header         { return w.writer.Header() }
func (w *unwrapOnlyWriter) Write(p []byte) (int, error) { return w.writer.Write(p) }
func (w *unwrapOnlyWriter) WriteHeader(status int)      { w.writer.WriteHeader(status) }
func (w *unwrapOnlyWriter) Unwrap() http.ResponseWriter { return w.writer }

func TestWriteResponseFlushesThroughUnwrapOnlyWrapper(t *testing.T) {
	iterator, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	generator.Send(&adk.AgentEvent{Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{Message: schema.AssistantMessage("hi", nil)}}})
	generator.Close()
	recorder := httptest.NewRecorder()
	wrapper := &unwrapOnlyWriter{writer: recorder}
	if err := WriteResponse(wrapper, context.Background(), iterator, StreamOptions{}); err != nil {
		t.Fatal(err)
	}
	if !recorder.Flushed {
		t.Fatal("WriteResponse did not flush through Unwrap-only ResponseWriter")
	}
}

func TestWriteResponseTerminatesStreamWhenPersistenceFails(t *testing.T) {
	iterator, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	generator.Send(&adk.AgentEvent{Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{Message: schema.AssistantMessage("hello", nil)}}})
	generator.Close()
	response := httptest.NewRecorder()
	expected := errors.New("message persistence failed")
	err := WriteResponse(response, context.Background(), iterator, StreamOptions{OnMessage: func(*schema.Message) error { return expected }})
	if !errors.Is(err, expected) || !strings.Contains(response.Body.String(), `"finishReason":"error"`) || !strings.HasSuffix(response.Body.String(), "data: [DONE]\n\n") {
		t.Fatalf("stream error=%v,body=%s", err, response.Body)
	}
}

func TestWriteResponseStreamsTextAndToolCalls(t *testing.T) {
	iterator, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	generator.Send(&adk.AgentEvent{Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{
		Role:    schema.Assistant,
		Message: schema.AssistantMessage("hello", []schema.ToolCall{{ID: "call-1", Type: "function", Function: schema.FunctionCall{Name: "orders.get", Arguments: `{"id":7}`}}}),
	}}})
	generator.Send(&adk.AgentEvent{Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{
		Role:     schema.Tool,
		ToolName: "orders.get",
		Message:  &schema.Message{Role: schema.Tool, ToolName: "orders.get", ToolCallID: "call-1", Content: `{"total":12}`},
	}}})
	generator.Close()
	response := httptest.NewRecorder()
	if err := WriteResponse(response, context.Background(), iterator, StreamOptions{MessageID: "assistant-1"}); err != nil {
		t.Fatal(err)
	}
	if response.Header().Get("Content-Type") != "text/event-stream; charset=utf-8" || response.Header().Get(ProtocolHeader) != "v1" {
		t.Fatalf("stream headers = %#v", response.Header())
	}
	body := response.Body.String()
	for _, expected := range []string{`"type":"start"`, `"type":"text-delta"`, `"delta":"hello"`, `"type":"tool-input-available"`, `"toolCallId":"call-1"`, `"type":"tool-output-available"`, `"total":12`, `"type":"finish"`, "data: [DONE]"} {
		if !strings.Contains(body, expected) {
			t.Fatalf("stream missing %q: %s", expected, body)
		}
	}
	for _, line := range strings.Split(body, "\n") {
		if !strings.HasPrefix(line, "data: {") {
			continue
		}
		var part map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &part); err != nil {
			t.Fatalf("invalid stream event %q: %v", line, err)
		}
	}
}

func TestWriteResponseUsesInterruptContextForApproval(t *testing.T) {
	iterator, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	generator.Send(&adk.AgentEvent{Action: &adk.AgentAction{Interrupted: &adk.InterruptInfo{
		InterruptContexts: []*adk.InterruptCtx{{
			ID: "agent:assistant;tool:orders.get:call-7",
			Info: map[string]any{
				"name":       "orders.get",
				"arguments":  `{"id":7}`,
				"risk":       "write",
				"toolCallId": "call-7",
			},
		}},
	}}})
	generator.Close()
	response := httptest.NewRecorder()
	if err := WriteResponse(response, context.Background(), iterator, StreamOptions{MessageID: "assistant-approval"}); err != nil {
		t.Fatal(err)
	}
	body := response.Body.String()
	for _, expected := range []string{
		`"type":"tool-approval-request"`,
		`"approvalId":"agent:assistant;tool:orders.get:call-7"`,
		`"toolCallId":"call-7"`,
		`"reason":"Approval required to run orders.get"`,
		`"risk":"write"`,
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("approval stream missing %q: %s", expected, body)
		}
	}
}

func TestMessagesConvertsEinoHistoryAndMetadata(t *testing.T) {
	history := []*schema.Message{
		schema.UserMessage("hello"),
		{Role: schema.Assistant, Content: "answer", ReasoningContent: "thinking", Extra: map[string]any{"spec": map[string]any{"type": "table"}}},
		schema.AssistantMessage("", []schema.ToolCall{{ID: "call-1", Type: "function", Function: schema.FunctionCall{Name: "orders.get", Arguments: `{"id":7}`}}}),
		{Role: schema.Tool, ToolName: "orders.get", ToolCallID: "call-1", Content: `{"total":12}`},
	}
	messages := Messages(history)
	if len(messages) != 3 || messages[0].Role != "user" || messages[0].Parts[0]["text"] != "hello" {
		t.Fatalf("messages = %#v", messages)
	}
	if messages[1].Parts[0]["type"] != "reasoning" || messages[1].Parts[1]["text"] != "answer" || messages[1].Parts[2]["type"] != "tool-call" {
		t.Fatalf("assistant parts = %#v", messages[1].Parts)
	}
	if messages[2].Role != "assistant" || messages[2].Parts[0]["status"] != "success" || messages[2].Parts[0]["toolName"] != "orders.get" {
		t.Fatalf("tool call message = %#v", messages[2])
	}
	if messages[2].Parts[0]["output"].(map[string]any)["total"] != float64(12) {
		t.Fatalf("tool result was not joined to its call: %#v", messages[2])
	}

	// Unfinished historical tool calls must not remain "running": orphaned calls settle as error,
	// while calls awaiting approval settle as pending.
	unfinished := Messages([]*schema.Message{
		schema.AssistantMessage("", []schema.ToolCall{{ID: "orphan-1", Type: "function", Function: schema.FunctionCall{Name: "ui_navigate", Arguments: `{"path":"/ai"}`}}}),
		{
			Role:      schema.Assistant,
			ToolCalls: []schema.ToolCall{{ID: "approve-1", Type: "function", Function: schema.FunctionCall{Name: "orders.delete", Arguments: `{}`}}},
			Extra:     map[string]any{"approvals": []map[string]any{{"type": "approval", "id": "a1", "toolCallId": "approve-1", "status": "pending"}}},
		},
	})
	if unfinished[0].Parts[0]["status"] != "error" || unfinished[0].Parts[0]["errorText"] != "Interrupted" {
		t.Fatalf("orphaned tool call = %#v", unfinished[0].Parts[0])
	}
	if unfinished[1].Parts[0]["status"] != "pending" {
		t.Fatalf("approval-waiting tool call = %#v", unfinished[1].Parts[0])
	}
}

func TestWriteResponseHonorsContextCancelDuringEventWait(t *testing.T) {
	iterator, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	defer generator.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- WriteResponse(httptest.NewRecorder(), ctx, iterator, StreamOptions{})
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("WriteResponse stalled after context cancellation during event wait")
	}
}

func TestWriteResponseHonorsContextCancelDuringMessageStream(t *testing.T) {
	sr, sw := schema.Pipe[*schema.Message](1)
	defer sw.Close()
	iterator, generator := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	generator.Send(&adk.AgentEvent{
		Output: &adk.AgentOutput{
			MessageOutput: &adk.MessageVariant{
				Role:          schema.Assistant,
				IsStreaming:   true,
				MessageStream: sr,
			},
		},
	})
	defer generator.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- WriteResponse(httptest.NewRecorder(), ctx, iterator, StreamOptions{})
	}()
	time.Sleep(15 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("WriteResponse stalled after context cancellation during message stream")
	}
}

func TestStreamWriteFailureReleasesReaderWithoutAnotherChunk(t *testing.T) {
	reader, writer := schema.Pipe[*schema.Message](0)
	defer writer.Close()
	go writer.Send(schema.AssistantMessage("first", nil), nil)
	failed := errors.New("response closed")
	_, _, _, err := writeMessageStream(t.Context(), func(any) error { return failed }, reader, schema.Assistant, "", "text", "reasoning", false, false)
	if !errors.Is(err, failed) {
		t.Fatal(err)
	}
	closed := make(chan bool, 1)
	go func() { closed <- writer.Send(schema.AssistantMessage("unused", nil), nil) }()
	select {
	case ok := <-closed:
		if !ok {
			t.Fatal("consumed another chunk after write failure")
		}
	case <-time.After(time.Second):
		t.Fatal("reader left open")
	}
}

func TestStreamRoleFallbackDoesNotChangeSharedChunks(t *testing.T) {
	chunk := &schema.Message{Content: "hello"}
	stream := schema.StreamReaderFromArray([]*schema.Message{chunk})
	_, _, msg, err := writeMessageStream(t.Context(), func(any) error { return nil }, stream, schema.Assistant, "", "text", "reasoning", false, false)
	if err != nil || msg.Role != schema.Assistant || chunk.Role != "" {
		t.Fatalf("fallback role=%q original role=%q err=%v", msg.Role, chunk.Role, err)
	}
}

func TestPullEventsReleasesFailedEventStream(t *testing.T) {
	iter, sender := adk.NewAsyncIteratorPair[*adk.AgentEvent]()
	reader, writer := schema.Pipe[*schema.Message](0)
	defer writer.Close()
	failure := errors.New("upstream failed")
	sender.Send(&adk.AgentEvent{Err: failure, Output: &adk.AgentOutput{MessageOutput: &adk.MessageVariant{IsStreaming: true, MessageStream: reader}}})
	sender.Close()
	next, stop := PullEvents(t.Context(), iter)
	defer stop()
	if _, err := next(); !errors.Is(err, failure) {
		t.Fatalf("failure: %v", err)
	}
	if _, err := next(); err != io.EOF {
		t.Fatalf("after failure: %v", err)
	}
	if !writer.Send(schema.UserMessage("late"), nil) {
		t.Fatal("message stream was not released")
	}
}

func TestCanceledPullDiscardsLateOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	discarded := make(chan string, 1)
	next, stop := pull(ctx, func() (string, error) {
		close(started)
		<-release
		return "late", nil
	}, nil, func(value string) { discarded <- value })
	defer stop()
	done := make(chan error, 1)
	go func() { _, err := next(); done <- err }()
	<-started
	cancel()
	err := <-done
	close(release)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	select {
	case v := <-discarded:
		if v != "late" {
			t.Fatal(v)
		}
	case <-time.After(time.Second):
		t.Fatal("unconsumed stream was retained after cancellation")
	}
}
