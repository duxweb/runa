package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/embedding"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/runa/ai"
	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/core/sse"
)

const defaultOpenAIBaseURL = "https://api.openai.com/v1"

// ResponsesDriver builds OpenAI Responses API (/v1/responses) chat models and reuses OpenAI embeddings.
type ResponsesDriver struct{}

func (ResponsesDriver) Name() string { return "openai-responses" }

func (ResponsesDriver) NewChatModel(_ context.Context, config ai.ModelConfig) (einomodel.ToolCallingChatModel, error) {
	if strings.TrimSpace(config.Model) == "" {
		return nil, errors.New("openai-responses: model name is required")
	}
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = defaultOpenAIBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")
	baseURL = strings.TrimSuffix(baseURL, "/responses")
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	return &responsesChatModel{
		apiKey:      config.APIKey,
		baseURL:     baseURL,
		model:       config.Model,
		maxTokens:   config.MaxTokens,
		temperature: config.Temperature,
		client:      &http.Client{Timeout: timeout},
	}, nil
}

func (ResponsesDriver) NewEmbedder(ctx context.Context, config ai.ModelConfig) (embedding.Embedder, error) {
	return Driver{}.NewEmbedder(ctx, config)
}

type responsesChatModel struct {
	apiKey      string
	baseURL     string
	model       string
	maxTokens   *int
	temperature *float32
	toolsMu     sync.RWMutex
	tools       []*schema.ToolInfo
	client      *http.Client
}

var _ einomodel.ToolCallingChatModel = (*responsesChatModel)(nil)

func (m *responsesChatModel) WithTools(tools []*schema.ToolInfo) (einomodel.ToolCallingChatModel, error) {
	return &responsesChatModel{
		apiKey: m.apiKey, baseURL: m.baseURL, model: m.model, maxTokens: m.maxTokens,
		temperature: m.temperature, client: m.client, tools: append([]*schema.ToolInfo(nil), tools...),
	}, nil
}

func (m *responsesChatModel) BindTools(tools []*schema.ToolInfo) error {
	m.toolsMu.Lock()
	defer m.toolsMu.Unlock()
	m.tools = append([]*schema.ToolInfo(nil), tools...)
	return nil
}

func (m *responsesChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.Message, error) {
	reqBody, err := m.buildRequest(input, false, opts...)
	if err != nil {
		return nil, err
	}
	resp, err := m.doRequest(ctx, reqBody)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := core.ReadAllLimit(resp.Body, 64<<20)
	if err != nil {
		return nil, err
	}
	var payload responsesObject
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("openai-responses: decode response: %w", err)
	}
	if err := payload.failure(); err != nil {
		return nil, err
	}
	return payload.toMessage(), nil
}

func (m *responsesChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...einomodel.Option) (*schema.StreamReader[*schema.Message], error) {
	reqBody, err := m.buildRequest(input, true, opts...)
	if err != nil {
		return nil, err
	}
	resp, err := m.doRequest(ctx, reqBody)
	if err != nil {
		return nil, err
	}

	reader, writer := schema.Pipe[*schema.Message](16)
	// Send blocks on a full pipe even after the HTTP context ends. Configure
	// idempotent reader close before publishing it to either goroutine.
	reader.SetAutomaticClose()
	work := ctx
	cancel := func() {}
	if m.client.Timeout > 0 {
		work, cancel = context.WithTimeout(ctx, m.client.Timeout)
	}
	// Custom transports may only unblock a stalled Read when Body.Close runs.
	closeBody := sync.OnceFunc(func() { _ = resp.Body.Close() })
	stop := context.AfterFunc(work, func() { reader.Close(); closeBody() })
	var terminalErr error
	go func() {
		defer cancel()
		defer stop()
		defer closeBody()
		defer writer.Close()
		streamResponsesSSE(resp.Body, writer)
		terminalErr = context.Cause(work)
	}()
	return schema.StreamReaderWithConvert(reader, func(msg *schema.Message) (*schema.Message, error) { return msg, nil }, schema.WithOnEOF(func() (any, error) {
		// Writer.Close synchronizes the final status with consumers.
		if terminalErr != nil {
			return nil, terminalErr
		}
		return nil, io.EOF
	})), nil
}

func (m *responsesChatModel) doRequest(ctx context.Context, payload map[string]any) (*http.Response, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.baseURL+"/responses", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+m.apiKey)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return nil, parseResponsesHTTPError(resp.StatusCode, resp.Status, body)
	}
	return resp, nil
}

func (m *responsesChatModel) buildRequest(messages []*schema.Message, stream bool, opts ...einomodel.Option) (map[string]any, error) {
	m.toolsMu.RLock()
	tools := m.tools
	m.toolsMu.RUnlock()
	options := einomodel.GetCommonOptions(&einomodel.Options{
		Model:       &m.model,
		MaxTokens:   m.maxTokens,
		Temperature: m.temperature,
		Tools:       tools,
	}, opts...)

	modelName := m.model
	if options.Model != nil && *options.Model != "" {
		modelName = *options.Model
	}

	var instructions []string
	items := make([]any, 0, len(messages))
	for _, msg := range messages {
		if msg == nil {
			continue
		}
		switch msg.Role {
		case schema.System:
			if text := strings.TrimSpace(msg.Content); text != "" {
				instructions = append(instructions, text)
			}
		case schema.User:
			items = append(items, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": msg.Content,
			})
		case schema.Assistant:
			if msg.Content != "" {
				items = append(items, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": msg.Content,
				})
			}
			for _, tc := range msg.ToolCalls {
				args := tc.Function.Arguments
				if strings.TrimSpace(args) == "" {
					args = "{}"
				}
				items = append(items, map[string]any{
					"type":      "function_call",
					"call_id":   tc.ID,
					"name":      tc.Function.Name,
					"arguments": args,
				})
			}
		case schema.Tool:
			items = append(items, map[string]any{
				"type":    "function_call_output",
				"call_id": msg.ToolCallID,
				"output":  msg.Content,
			})
		}
	}

	req := map[string]any{
		"model":  modelName,
		"input":  items,
		"stream": stream,
	}
	if len(instructions) > 0 {
		req["instructions"] = strings.Join(instructions, "\n\n")
	}
	if options.MaxTokens != nil && *options.MaxTokens > 0 {
		req["max_output_tokens"] = *options.MaxTokens
	}
	if options.Temperature != nil {
		req["temperature"] = *options.Temperature
	}
	if len(options.Tools) > 0 {
		tools := make([]map[string]any, 0, len(options.Tools))
		for _, tool := range options.Tools {
			if tool == nil {
				continue
			}
			def := map[string]any{
				"type":        "function",
				"name":        tool.Name,
				"description": tool.Desc,
			}
			if tool.ParamsOneOf != nil {
				if js, err := tool.ParamsOneOf.ToJSONSchema(); err == nil && js != nil {
					def["parameters"] = js
				}
			}
			tools = append(tools, def)
		}
		if len(tools) > 0 {
			req["tools"] = tools
		}
	}
	return req, nil
}

type responsesObject struct {
	Status string              `json:"status"`
	Output []responsesOutItem  `json:"output"`
	Usage  *responsesUsage     `json:"usage"`
	Error  *responsesErrorBody `json:"error"`
}

type responsesOutItem struct {
	Type      string                 `json:"type"`
	ID        string                 `json:"id"`
	CallID    string                 `json:"call_id"`
	Name      string                 `json:"name"`
	Arguments string                 `json:"arguments"`
	Content   []responsesContentPart `json:"content"`
	Summary   []responsesContentPart `json:"summary"`
}

type responsesContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responsesUsage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
	TotalTokens  int `json:"total_tokens"`
}

type responsesErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (r *responsesObject) failure() error {
	if r.Error != nil && r.Error.Message != "" {
		return fmt.Errorf("openai-responses: %s", r.Error.Message)
	}
	switch r.Status {
	case "failed", "incomplete", "cancelled", "canceled":
		return fmt.Errorf("openai-responses: response %s", r.Status)
	}
	return nil
}

func (r *responsesObject) toMessage() *schema.Message {
	msg := &schema.Message{Role: schema.Assistant}
	var textBuf, reasonBuf strings.Builder
	for _, item := range r.Output {
		switch item.Type {
		case "message":
			for _, part := range item.Content {
				if part.Text != "" {
					textBuf.WriteString(part.Text)
				}
			}
		case "reasoning":
			for _, part := range item.Summary {
				if part.Text != "" {
					reasonBuf.WriteString(part.Text)
				}
			}
		case "function_call":
			idx := len(msg.ToolCalls)
			msg.ToolCalls = append(msg.ToolCalls, schema.ToolCall{
				Index: &idx,
				ID:    item.CallID,
				Type:  "function",
				Function: schema.FunctionCall{
					Name:      item.Name,
					Arguments: item.Arguments,
				},
			})
		}
	}
	msg.Content = textBuf.String()
	msg.ReasoningContent = reasonBuf.String()
	msg.ResponseMeta = responseMeta(r.Usage, len(msg.ToolCalls) > 0)
	return msg
}

func responseMeta(usage *responsesUsage, hasTools bool) *schema.ResponseMeta {
	meta := &schema.ResponseMeta{FinishReason: "stop"}
	if hasTools {
		meta.FinishReason = "tool_calls"
	}
	if usage != nil {
		total := usage.TotalTokens
		if total == 0 {
			total = usage.InputTokens + usage.OutputTokens
		}
		meta.Usage = &schema.TokenUsage{
			PromptTokens:     usage.InputTokens,
			CompletionTokens: usage.OutputTokens,
			TotalTokens:      total,
		}
	}
	return meta
}

func streamResponsesSSE(body io.Reader, writer *schema.StreamWriter[*schema.Message]) {
	toolIndexByOutput := map[int]int{}
	nextToolIndex := 0
	flush := func(event sse.Event) bool {
		raw := bytes.TrimSpace(event.Data)
		if len(raw) == 0 {
			return true
		}
		if bytes.Equal(raw, []byte("[DONE]")) {
			return false
		}
		var frame struct {
			Type        string              `json:"type"`
			Delta       string              `json:"delta"`
			OutputIndex int                 `json:"output_index"`
			Item        *responsesOutItem   `json:"item"`
			Response    *responsesObject    `json:"response"`
			Error       *responsesErrorBody `json:"error"`
			Message     string              `json:"message"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			writer.Send(nil, fmt.Errorf("openai-responses: invalid sse json: %w", err))
			return false
		}
		kind := frame.Type
		if kind == "" {
			kind = event.Name
		}
		switch kind {
		case "response.output_text.delta":
			if frame.Delta != "" {
				return !writer.Send(&schema.Message{Role: schema.Assistant, Content: frame.Delta}, nil)
			}
		case "response.reasoning_summary_text.delta":
			if frame.Delta != "" {
				return !writer.Send(&schema.Message{Role: schema.Assistant, ReasoningContent: frame.Delta}, nil)
			}
		case "response.output_item.added":
			if frame.Item != nil && frame.Item.Type == "function_call" {
				idx := nextToolIndex
				nextToolIndex++
				toolIndexByOutput[frame.OutputIndex] = idx
				i := idx
				return !writer.Send(&schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{{
						Index: &i,
						ID:    frame.Item.CallID,
						Type:  "function",
						Function: schema.FunctionCall{
							Name:      frame.Item.Name,
							Arguments: frame.Item.Arguments,
						},
					}},
				}, nil)
			}
		case "response.function_call_arguments.delta":
			if frame.Delta != "" {
				idx, ok := toolIndexByOutput[frame.OutputIndex]
				if !ok {
					idx = nextToolIndex
					nextToolIndex++
					toolIndexByOutput[frame.OutputIndex] = idx
				}
				i := idx
				return !writer.Send(&schema.Message{
					Role: schema.Assistant,
					ToolCalls: []schema.ToolCall{{
						Index:    &i,
						Type:     "function",
						Function: schema.FunctionCall{Arguments: frame.Delta},
					}},
				}, nil)
			}
		case "response.completed":
			var usage *responsesUsage
			if frame.Response != nil {
				if err := frame.Response.failure(); err != nil {
					writer.Send(nil, err)
					return false
				}
				usage = frame.Response.Usage
			}
			writer.Send(&schema.Message{Role: schema.Assistant, ResponseMeta: responseMeta(usage, nextToolIndex > 0)}, nil)
			return false
		case "response.failed", "response.incomplete", "response.cancelled", "response.canceled", "error":
			msg := frame.Message
			if frame.Error != nil && frame.Error.Message != "" {
				msg = frame.Error.Message
			} else if frame.Response != nil && frame.Response.Error != nil && frame.Response.Error.Message != "" {
				msg = frame.Response.Error.Message
			}
			if msg == "" {
				msg = "upstream response failed"
			}
			writer.Send(nil, fmt.Errorf("openai-responses: %s", msg))
			return false
		}
		return true
	}

	for event, err := range sse.Events(body, 4<<20) {
		if err != nil {
			writer.Send(nil, err)
			return
		}
		if !flush(event) {
			return
		}
	}
	writer.Send(nil, fmt.Errorf("openai-responses: stream ended before terminal event: %w", io.ErrUnexpectedEOF))
}

func parseResponsesHTTPError(statusCode int, status string, body []byte) error {
	var parsed struct {
		Error *responsesErrorBody `json:"error"`
		Msg   string              `json:"message"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Error != nil && parsed.Error.Message != "" {
			return fmt.Errorf("status code: %d, status: %s, message: %s", statusCode, status, parsed.Error.Message)
		}
		if parsed.Msg != "" {
			return fmt.Errorf("status code: %d, status: %s, message: %s", statusCode, status, parsed.Msg)
		}
	}
	snippet := strings.TrimSpace(string(body))
	if len(snippet) > 300 {
		snippet = snippet[:300]
	}
	if snippet == "" {
		return fmt.Errorf("status code: %d, status: %s", statusCode, status)
	}
	return fmt.Errorf("status code: %d, status: %s, message: %s", statusCode, status, snippet)
}
