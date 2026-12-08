package uistream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

const ProtocolHeader = "x-vercel-ai-ui-message-stream"

var messageSequence atomic.Uint64

var sseBufPool = sync.Pool{
	New: func() any {
		return bytes.NewBuffer(make([]byte, 0, 256))
	},
}

type sseStart struct {
	Type            string         `json:"type"`
	MessageID       string         `json:"messageId"`
	MessageMetadata map[string]any `json:"messageMetadata,omitempty"`
}

type ssePartLifecycle struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type sseDelta struct {
	Type  string `json:"type"`
	ID    string `json:"id"`
	Delta string `json:"delta"`
}

type sseError struct {
	Type      string `json:"type"`
	ErrorText string `json:"errorText"`
}

type sseFinish struct {
	Type         string `json:"type"`
	FinishReason string `json:"finishReason"`
}

type sseToolInputStart struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
}

type sseToolInputAvailable struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Input      any    `json:"input"`
}

type sseToolOutputAvailable struct {
	Type       string `json:"type"`
	ToolCallID string `json:"toolCallId"`
	ToolName   string `json:"toolName"`
	Output     any    `json:"output"`
}

type sseMetadata struct {
	Type            string         `json:"type"`
	MessageMetadata map[string]any `json:"messageMetadata"`
}

type Message struct {
	ID       string           `json:"id"`
	Role     string           `json:"role"`
	Parts    []map[string]any `json:"parts"`
	Metadata map[string]any   `json:"metadata,omitempty"`
}

type StreamOptions struct {
	MessageID    string
	Metadata     map[string]any
	OnFirstToken func()
	OnMessage    func(*schema.Message) error
	OnApproval   func(*adk.InterruptCtx) error
	OnInterrupt  func(*adk.InterruptCtx) error
}

func WriteResponse(w http.ResponseWriter, ctx context.Context, events *adk.AsyncIterator[*adk.AgentEvent], options StreamOptions) (resultErr error) {
	if events == nil {
		return errors.New("uistream: event stream is required")
	}
	if options.MessageID == "" {
		options.MessageID = "assistant-" + strconv.FormatUint(messageSequence.Add(1), 10)
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set(ProtocolHeader, "v1")
	controller := http.NewResponseController(w)
	firstTokenSeen := false
	write := func(part any) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !firstTokenSeen && options.OnFirstToken != nil {
			switch typed := part.(type) {
			case sseDelta:
				if typed.Type == "text-delta" || typed.Type == "reasoning-delta" {
					firstTokenSeen = true
					options.OnFirstToken()
				}
			case map[string]any:
				if kind, _ := typed["type"].(string); kind == "text-delta" || kind == "reasoning-delta" {
					firstTokenSeen = true
					options.OnFirstToken()
				}
			}
		}
		buf := sseBufPool.Get().(*bytes.Buffer)
		buf.Reset()
		buf.WriteString("data: ")
		encErr := json.NewEncoder(buf).Encode(part)
		if encErr != nil {
			if buf.Cap() <= 64<<10 {
				sseBufPool.Put(buf)
			}
			return encErr
		}
		buf.WriteByte('\n')
		_, writeErr := w.Write(buf.Bytes())
		if buf.Cap() <= 64<<10 {
			sseBufPool.Put(buf)
		}
		if writeErr != nil {
			return writeErr
		}
		if err := controller.Flush(); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !errors.Is(err, http.ErrNotSupported) {
				return err
			}
		}
		return nil
	}
	if err := write(sseStart{Type: "start", MessageID: options.MessageID, MessageMetadata: options.Metadata}); err != nil {
		return err
	}
	textID := options.MessageID + ":text"
	reasoningID := options.MessageID + ":reasoning"
	textOpen, reasoningOpen := false, false
	defer func() {
		if resultErr == nil || ctx.Err() != nil {
			return
		}
		_ = closeParts(write, textID, reasoningID, textOpen, reasoningOpen)
		_ = write(sseError{Type: "error", ErrorText: resultErr.Error()})
		_ = write(sseFinish{Type: "finish", FinishReason: "error"})
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
		_ = controller.Flush()
	}()
	finishReason := "stop"
	type eventResult struct {
		event *adk.AgentEvent
		ok    bool
	}
	eventCh := make(chan eventResult)
	pumpStop := make(chan struct{})
	go func() {
		defer close(eventCh)
		for {
			event, ok := events.Next()
			select {
			case eventCh <- eventResult{event: event, ok: ok}:
				if !ok {
					return
				}
			case <-pumpStop:
				return
			}
		}
	}()
	defer close(pumpStop)

eventLoop:
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var event *adk.AgentEvent
		select {
		case <-ctx.Done():
			return ctx.Err()
		case res, open := <-eventCh:
			if !open || !res.ok {
				break eventLoop
			}
			event = res.event
		}
		if event == nil {
			continue
		}
		if event.Err != nil {
			return event.Err
		}
		if event.Output != nil && event.Output.MessageOutput != nil {
			variant := event.Output.MessageOutput
			var err error
			if variant.IsStreaming {
				var message *schema.Message
				textOpen, reasoningOpen, message, err = writeMessageStream(ctx, write, variant.MessageStream, variant.Role, variant.ToolName, textID, reasoningID, textOpen, reasoningOpen)
				if err == nil && message != nil && options.OnMessage != nil {
					err = options.OnMessage(message)
				}
			} else if variant.Message != nil {
				textOpen, reasoningOpen, err = writeMessage(write, variant.Message, variant.Role, variant.ToolName, textID, reasoningID, textOpen, reasoningOpen)
				if err == nil && options.OnMessage != nil {
					err = options.OnMessage(variant.Message)
				}
			}
			if err != nil {
				return err
			}
		}
		if event.Action != nil && event.Action.Interrupted != nil {
			for _, interrupted := range event.Action.Interrupted.InterruptContexts {
				if interrupted == nil {
					continue
				}
				if options.OnInterrupt != nil {
					if err := options.OnInterrupt(interrupted); err != nil {
						return err
					}
				}
				var details struct {
					Client bool `json:"client"`
				}
				data, _ := json.Marshal(interrupted.Info)
				_ = json.Unmarshal(data, &details)
				if details.Client {
					finishReason = "tool-calls"
					continue
				}
				approval, ok := approvalPayload(interrupted.Info, interrupted.ID)
				if !ok {
					continue
				}
				if options.OnApproval != nil {
					if err := options.OnApproval(interrupted); err != nil {
						return err
					}
				}
				if err := write(approval); err != nil {
					return err
				}
			}
		}
	}
	if err := closeParts(write, textID, reasoningID, textOpen, reasoningOpen); err != nil {
		return err
	}
	if err := write(sseFinish{Type: "finish", FinishReason: finishReason}); err != nil {
		return err
	}
	_, err := io.WriteString(w, "data: [DONE]\n\n")
	if err == nil {
		if flushErr := controller.Flush(); flushErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !errors.Is(flushErr, http.ErrNotSupported) {
				return flushErr
			}
		}
	}
	return err
}

func WriteEvents(w http.ResponseWriter, ctx context.Context, events *adk.AsyncIterator[*adk.AgentEvent], options StreamOptions) error {
	return WriteResponse(w, ctx, events, options)
}

// Messages converts native history into Lumi conversation parts and joins tool results.
func Messages(history []*schema.Message) []Message {
	result := make([]Message, 0, len(history))
	calls := make(map[string]map[string]any)
	pendingApprovals := make(map[string]bool)
	for index, message := range history {
		if message == nil {
			continue
		}
		id := "message-" + strconv.Itoa(index+1)
		if customID, ok := message.Extra["id"].(string); ok && customID != "" {
			id = customID
		}
		role := string(message.Role)
		if message.Role == schema.Tool {
			role = "assistant"
			if len(result) > 0 && result[len(result)-1].Role == role {
				id = result[len(result)-1].ID
			}
		}
		if len(result) == 0 || result[len(result)-1].ID != id || result[len(result)-1].Role != role {
			result = append(result, Message{ID: id, Role: role, Parts: make([]map[string]any, 0, 3)})
		}
		converted := &result[len(result)-1]
		if message.ReasoningContent != "" {
			converted.Parts = append(converted.Parts, map[string]any{"type": "reasoning", "text": message.ReasoningContent, "state": "done"})
		}
		if message.Role != schema.Tool && message.Content != "" {
			converted.Parts = append(converted.Parts, map[string]any{"type": "text", "text": message.Content, "state": "done"})
		}
		for _, call := range message.ToolCalls {
			part := map[string]any{"type": "tool-call", "toolCallId": call.ID, "toolName": call.Function.Name, "status": "running", "input": decodeJSON(call.Function.Arguments)}
			calls[call.ID] = part
			converted.Parts = append(converted.Parts, part)
		}
		if message.Role == schema.Tool {
			part := calls[message.ToolCallID]
			if part == nil {
				part = map[string]any{"type": "tool-call", "toolCallId": message.ToolCallID, "toolName": message.ToolName}
				converted.Parts = append(converted.Parts, part)
				calls[message.ToolCallID] = part
			}
			part["status"], part["output"] = "success", decodeJSON(message.Content)
			if output, ok := part["output"].(map[string]any); ok {
				if reason, ok := output["error"].(string); ok {
					part["status"], part["errorText"] = "error", reason
				}
			}
		}
		if rawApprovals, ok := message.Extra["approvals"]; ok {
			if encoded, err := json.Marshal(rawApprovals); err == nil {
				var items []struct {
					Status     string `json:"status"`
					ToolCallID string `json:"toolCallId"`
				}
				if json.Unmarshal(encoded, &items) == nil {
					for _, item := range items {
						if item.Status == "pending" && item.ToolCallID != "" {
							pendingApprovals[item.ToolCallID] = true
						}
					}
				}
			}
		}
		appendExtraParts(converted, message.Extra)
	}
	for callID, part := range calls {
		if part["status"] != "running" {
			continue
		}
		if pendingApprovals[callID] {
			part["status"] = "pending"
		} else {
			part["status"] = "error"
			part["errorText"] = "Interrupted"
		}
	}
	return result
}

func writeMessageStream(ctx context.Context, write func(any) error, stream *schema.StreamReader[*schema.Message], role schema.RoleType, toolName, textID, reasoningID string, textOpen, reasoningOpen bool) (bool, bool, *schema.Message, error) {
	if stream == nil {
		return textOpen, reasoningOpen, nil, nil
	}
	type chunkResult struct {
		msg *schema.Message
		err error
	}
	chunkCh := make(chan chunkResult)
	stop := make(chan struct{})
	go func() {
		defer close(chunkCh)
		defer stream.Close()
		for {
			msg, err := stream.Recv()
			select {
			case chunkCh <- chunkResult{msg: msg, err: err}:
				if err != nil {
					return
				}
			case <-stop:
				return
			}
		}
	}()
	defer close(stop)

	var messageChunks []*schema.Message
chunkLoop:
	for {
		if err := ctx.Err(); err != nil {
			return textOpen, reasoningOpen, nil, err
		}
		var message *schema.Message
		select {
		case <-ctx.Done():
			return textOpen, reasoningOpen, nil, ctx.Err()
		case res, open := <-chunkCh:
			if !open || errors.Is(res.err, io.EOF) {
				break chunkLoop
			}
			if res.err != nil {
				return textOpen, reasoningOpen, nil, res.err
			}
			message = res.msg
		}
		if message == nil {
			continue
		}
		if role != schema.Tool && message.Role != schema.Tool && message.Content != "" {
			if !textOpen {
				if err := write(ssePartLifecycle{Type: "text-start", ID: textID}); err != nil {
					return textOpen, reasoningOpen, nil, err
				}
				textOpen = true
			}
			if err := write(sseDelta{Type: "text-delta", ID: textID, Delta: message.Content}); err != nil {
				return textOpen, reasoningOpen, nil, err
			}
		}
		if role != schema.Tool && message.Role != schema.Tool && message.ReasoningContent != "" {
			if !reasoningOpen {
				if err := write(ssePartLifecycle{Type: "reasoning-start", ID: reasoningID}); err != nil {
					return textOpen, reasoningOpen, nil, err
				}
				reasoningOpen = true
			}
			if err := write(sseDelta{Type: "reasoning-delta", ID: reasoningID, Delta: message.ReasoningContent}); err != nil {
				return textOpen, reasoningOpen, nil, err
			}
		}
		messageChunks = append(messageChunks, message)
	}
	var combined *schema.Message
	if len(messageChunks) > 0 {
		for _, message := range messageChunks {
			if message.Role == "" {
				message.Role = role
			}
		}
		var err error
		combined, err = schema.ConcatMessages(messageChunks)
		if err != nil {
			return textOpen, reasoningOpen, nil, err
		}
		if role == schema.Tool || combined.Role == schema.Tool {
			if combined.ToolName == "" {
				combined.ToolName = toolName
			}
			if err := write(sseToolOutputAvailable{Type: "tool-output-available", ToolCallID: combined.ToolCallID, ToolName: combined.ToolName, Output: decodeJSON(combined.Content)}); err != nil {
				return textOpen, reasoningOpen, nil, err
			}
		} else if err := writeToolCalls(write, combined.ToolCalls); err != nil {
			return textOpen, reasoningOpen, nil, err
		}
		if err := writeExtraParts(write, combined); err != nil {
			return textOpen, reasoningOpen, nil, err
		}
	}
	return textOpen, reasoningOpen, combined, nil
}

func writeMessage(write func(any) error, message *schema.Message, role schema.RoleType, toolName, textID, reasoningID string, textOpen, reasoningOpen bool) (bool, bool, error) {
	if role == schema.Tool || message.Role == schema.Tool {
		if err := write(sseToolOutputAvailable{Type: "tool-output-available", ToolCallID: message.ToolCallID, ToolName: toolName, Output: decodeJSON(message.Content)}); err != nil {
			return textOpen, reasoningOpen, err
		}
		return textOpen, reasoningOpen, writeExtraParts(write, message)
	}
	if message.Content != "" {
		if !textOpen {
			if err := write(ssePartLifecycle{Type: "text-start", ID: textID}); err != nil {
				return textOpen, reasoningOpen, err
			}
			textOpen = true
		}
		if err := write(sseDelta{Type: "text-delta", ID: textID, Delta: message.Content}); err != nil {
			return textOpen, reasoningOpen, err
		}
	}
	if message.ReasoningContent != "" {
		if !reasoningOpen {
			if err := write(ssePartLifecycle{Type: "reasoning-start", ID: reasoningID}); err != nil {
				return textOpen, reasoningOpen, err
			}
			reasoningOpen = true
		}
		if err := write(sseDelta{Type: "reasoning-delta", ID: reasoningID, Delta: message.ReasoningContent}); err != nil {
			return textOpen, reasoningOpen, err
		}
	}
	if len(message.ToolCalls) > 0 {
		if err := writeToolCalls(write, message.ToolCalls); err != nil {
			return textOpen, reasoningOpen, err
		}
	}
	if err := writeExtraParts(write, message); err != nil {
		return textOpen, reasoningOpen, err
	}
	return textOpen, reasoningOpen, nil
}

func writeExtraParts(write func(any) error, native *schema.Message) error {
	message := Message{ID: "extra"}
	if id, ok := native.Extra["id"].(string); ok {
		message.ID = id
	}
	appendExtraParts(&message, native.Extra)
	for index, part := range message.Parts {
		kind, _ := part["type"].(string)
		var chunk map[string]any
		switch kind {
		case "file":
			chunk = map[string]any{"type": "file", "url": part["url"], "mediaType": part["mediaType"]}
			if part["filename"] != nil {
				chunk["filename"] = part["filename"]
			}
		case "source":
			id := part["id"]
			if id == nil {
				id = message.ID + ":source:" + strconv.Itoa(index)
			}
			chunk = map[string]any{"type": "source-url", "sourceId": id, "url": part["url"]}
			if part["title"] != nil {
				chunk["title"] = part["title"]
			}
		case "tool-call":
			id, _ := part["toolCallId"].(string)
			name, _ := part["toolName"].(string)
			if err := writeToolCalls(write, []schema.ToolCall{{ID: id, Function: schema.FunctionCall{Name: name, Arguments: "{}"}}}); err != nil {
				return err
			}
			chunk = map[string]any{"type": "tool-output-available", "toolCallId": id, "toolName": name, "output": part["output"]}
		default:
			chunk = map[string]any{"type": "data-" + kind, "data": part}
			if part["id"] != nil {
				chunk["id"] = part["id"]
			}
		}
		if err := write(chunk); err != nil {
			return err
		}
	}
	if message.Metadata != nil {
		return write(sseMetadata{Type: "message-metadata", MessageMetadata: message.Metadata})
	}
	return nil
}

func writeToolCalls(write func(any) error, calls []schema.ToolCall) error {
	for _, call := range calls {
		var input any
		if err := json.Unmarshal([]byte(call.Function.Arguments), &input); err != nil {
			input = call.Function.Arguments
		}
		if err := write(sseToolInputStart{Type: "tool-input-start", ToolCallID: call.ID, ToolName: call.Function.Name}); err != nil {
			return err
		}
		if err := write(sseToolInputAvailable{Type: "tool-input-available", ToolCallID: call.ID, ToolName: call.Function.Name, Input: input}); err != nil {
			return err
		}
	}
	return nil
}

func closeParts(write func(any) error, textID, reasoningID string, textOpen, reasoningOpen bool) error {
	if textOpen {
		if err := write(ssePartLifecycle{Type: "text-end", ID: textID}); err != nil {
			return err
		}
	}
	if reasoningOpen {
		if err := write(ssePartLifecycle{Type: "reasoning-end", ID: reasoningID}); err != nil {
			return err
		}
	}
	return nil
}

func approvalPayload(value any, id string) (map[string]any, bool) {
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, false
	}
	var data map[string]any
	if json.Unmarshal(encoded, &data) != nil {
		return nil, false
	}
	name, _ := data["name"].(string)
	toolCallID, _ := data["toolCallId"].(string)
	if toolCallID == "" {
		toolCallID, _ = data["callId"].(string)
	}
	if name == "" || toolCallID == "" {
		return nil, false
	}
	arguments, _ := data["arguments"].(string)
	descriptor := map[string]any{"name": name, "arguments": arguments}
	if risk, exists := data["risk"]; exists {
		descriptor["risk"] = risk
	}
	reason, _ := data["reason"].(string)
	if reason == "" {
		reason = "Approval required to run " + name
	}
	return map[string]any{
		"type":               "tool-approval-request",
		"approvalId":         id,
		"toolCallId":         toolCallID,
		"reason":             reason,
		"approvalDescriptor": descriptor,
	}, true
}

func appendExtraParts(message *Message, extra map[string]any) {
	add := func(kind string, value any) {
		encoded, err := json.Marshal(value)
		if err != nil {
			return
		}
		var part map[string]any
		if json.Unmarshal(encoded, &part) != nil || part == nil {
			return
		}
		if kind != "" {
			part["type"] = kind
		}
		message.Parts = append(message.Parts, part)
	}
	for _, key := range []string{"parts", "approvals", "sources", "files"} {
		value, exists := extra[key]
		if !exists {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			continue
		}
		var parts []map[string]any
		if json.Unmarshal(encoded, &parts) != nil {
			continue
		}
		kind := map[string]string{"approvals": "approval", "sources": "source", "files": "file"}[key]
		for _, part := range parts {
			add(kind, part)
		}
	}
	for _, kind := range []string{"approval", "question", "answer", "plan", "diff"} {
		if value, exists := extra[kind]; exists {
			add(kind, value)
		}
	}
	if value, ok := extra["spec"]; ok {
		message.Parts = append(message.Parts, map[string]any{"type": "tool-call", "toolCallId": message.ID + ":spec", "toolName": "render", "status": "done", "output": value})
	}
	if value, ok := extra["metadata"].(map[string]any); ok {
		message.Metadata = value
	}
}

func decodeJSON(value string) any {
	var decoded any
	if json.Unmarshal([]byte(value), &decoded) == nil {
		return decoded
	}
	return strings.TrimSpace(value)
}
