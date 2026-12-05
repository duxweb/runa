package agent

import (
	"context"
	"encoding/json"

	einoTool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	einoschema "github.com/eino-contrib/jsonschema"
)

// ClientTool describes an action executed by the authenticated browser.
type ClientTool struct {
	Name        string
	Description string
	InputSchema *einoschema.Schema
}

// ClientToolInfo identifies a browser call persisted before the stream finishes.
type ClientToolInfo struct {
	Name       string `json:"name"`
	Arguments  string `json:"arguments"`
	ToolCallID string `json:"toolCallId"`
	Client     bool   `json:"client"`
}

type ClientToolResult struct {
	Output json.RawMessage `json:"output"`
	Error  string          `json:"error,omitempty"`
}

type frontendTool struct{ definition ClientTool }

func (tool *frontendTool) Info(context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{Name: tool.definition.Name, Desc: tool.definition.Description, ParamsOneOf: schema.NewParamsOneOfByJSONSchema(tool.definition.InputSchema)}, nil
}

func (tool *frontendTool) InvokableRun(ctx context.Context, arguments string, _ ...einoTool.Option) (string, error) {
	interrupted, hasState, state := einoTool.GetInterruptState[ClientToolInfo](ctx)
	if !interrupted || !hasState {
		state = ClientToolInfo{Name: tool.definition.Name, Arguments: arguments, ToolCallID: compose.GetToolCallID(ctx), Client: true}
	}
	target, hasResult, result := einoTool.GetResumeContext[ClientToolResult](ctx)
	if !interrupted || !target || !hasResult {
		return "", einoTool.StatefulInterrupt(ctx, state, state)
	}
	if result.Error != "" {
		data, err := json.Marshal(map[string]string{"error": result.Error})
		return string(data), err
	}
	if len(result.Output) == 0 {
		return "null", nil
	}
	return string(result.Output), nil
}
