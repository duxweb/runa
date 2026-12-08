package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/adk/middlewares/summarization"
	"github.com/cloudwego/eino/components/model"
	einoTool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/runa/ai/tool"
	einoschema "github.com/eino-contrib/jsonschema"
)

type ApprovalMode string

const (
	ApprovalAsk  ApprovalMode = "ask"
	ApprovalAuto ApprovalMode = "auto"
)

var ErrPermissionCheckRequired = errors.New("ai: tool permission callback is required")

// ApprovalInfo is user-facing data attached to a pending write action.
type ApprovalInfo struct {
	Name       string    `json:"name"`
	Arguments  string    `json:"arguments"`
	Risk       tool.Risk `json:"risk"`
	ToolCallID string    `json:"toolCallId"`
}

// ApprovalDecision is passed to the Eino checkpoint when resuming a tool call.
type ApprovalDecision struct {
	Approved bool `json:"approved"`
}

// AuditRecord describes one tool attempt.
type AuditRecord struct {
	Name       string
	Permission string
	Risk       tool.Risk
	Arguments  json.RawMessage
	StartedAt  time.Time
	Duration   time.Duration
	Success    bool
	Error      string
}

// Config controls the Agent assembled from a model and permission-filtered tools.
type Config struct {
	Name            string
	Description     string
	Instruction     string
	Model           model.ToolCallingChatModel
	Tools           *tool.Registry
	Can             func(string) bool
	Approval        ApprovalMode
	CheckpointStore adk.CheckPointStore
	MaxIterations   int
	Failover        *adk.ModelFailoverConfig[*schema.Message]
	Summarization   *summarization.Config
	Middleware      []adk.ChatModelAgentMiddleware
	Audit           func(context.Context, AuditRecord) error
	ClientTools     []ClientTool
}

// Agent runs an Eino ADK ChatModelAgent and exposes its checkpoint controls.
type Agent struct {
	Runner *adk.Runner
}

// New assembles an Eino agent from the selected model and permitted tools.
func New(ctx context.Context, config Config) (*Agent, error) {
	if config.Model == nil {
		return nil, errors.New("ai: chat model is required")
	}
	if config.Tools != nil && config.Can == nil {
		return nil, ErrPermissionCheckRequired
	}
	if config.Approval == "" {
		config.Approval = ApprovalAsk
	}
	if config.Approval != ApprovalAsk && config.Approval != ApprovalAuto {
		return nil, fmt.Errorf("ai: unsupported approval mode %q", config.Approval)
	}
	definitions := []tool.Info(nil)
	if config.Tools != nil {
		definitions = config.Tools.Visible(config.Can)
	}
	tools := make([]einoTool.BaseTool, 0, len(definitions))
	for _, definition := range definitions {
		tools = append(tools, &registeredTool{definition: definition, approval: config.Approval, audit: config.Audit, can: config.Can})
	}
	names := make(map[string]bool)
	for _, definition := range definitions {
		names[definition.Name] = true
	}
	for _, definition := range config.ClientTools {
		if names[definition.Name] || definition.Name == "" || definition.Description == "" || definition.InputSchema == nil {
			return nil, errors.New("ai: client tools require unique names, descriptions, and input schemas")
		}
		names[definition.Name] = true
		tools = append(tools, &frontendTool{definition: definition})
	}
	aliases := map[string]string{}
	for name := range names {
		alias := providerName(name)
		if previous := aliases[alias]; previous != "" && previous != name {
			return nil, fmt.Errorf("ai: provider tool name collision between %s and %s", previous, name)
		}
		aliases[alias] = name
	}
	handlers := append([]adk.ChatModelAgentMiddleware(nil), config.Middleware...)
	if config.Summarization != nil {
		middleware, err := summarization.New(ctx, config.Summarization)
		if err != nil {
			return nil, fmt.Errorf("ai: create summarization middleware: %w", err)
		}
		handlers = append(handlers, middleware)
	}
	failover := config.Failover
	if failover != nil && failover.GetFailoverModel != nil {
		cloned := *failover
		get := failover.GetFailoverModel
		cloned.GetFailoverModel = func(ctx context.Context, state *adk.FailoverContext[*schema.Message]) (model.BaseModel[*schema.Message], []*schema.Message, error) {
			fallback, messages, err := get(ctx, state)
			if fallback != nil {
				fallback = &toolNamesModel{base: fallback}
			}
			return fallback, messages, err
		}
		failover = &cloned
	}
	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:                config.Name,
		Description:         config.Description,
		Instruction:         config.Instruction,
		Model:               &toolNamesModel{base: config.Model},
		MaxIterations:       config.MaxIterations,
		ToolsConfig:         adk.ToolsConfig{ToolsNodeConfig: compose.ToolsNodeConfig{Tools: tools}},
		Handlers:            handlers,
		ModelFailoverConfig: failover,
		GenModelInput: func(_ context.Context, instruction string, input *adk.AgentInput) ([]*schema.Message, error) {
			msgs := make([]*schema.Message, 0, len(input.Messages)+1)
			if instruction != "" {
				msgs = append(msgs, schema.SystemMessage(instruction))
			}
			msgs = append(msgs, input.Messages...)
			return msgs, nil
		},
	})
	if err != nil {
		return nil, err
	}
	return &Agent{Runner: adk.NewRunner(ctx, adk.RunnerConfig{Agent: agent, EnableStreaming: true, CheckPointStore: config.CheckpointStore})}, nil
}

func (agent *Agent) Run(ctx context.Context, messages []*schema.Message, options ...adk.AgentRunOption) *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.Message]] {
	return agent.Runner.Run(ctx, messages, options...)
}

func (agent *Agent) Query(ctx context.Context, query string, options ...adk.AgentRunOption) *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.Message]] {
	return agent.Runner.Query(ctx, query, options...)
}

func (agent *Agent) Resume(ctx context.Context, checkpointID string, options ...adk.AgentRunOption) (*adk.AsyncIterator[*adk.TypedAgentEvent[*schema.Message]], error) {
	return agent.Runner.Resume(ctx, checkpointID, options...)
}

func (agent *Agent) ResumeWithParams(ctx context.Context, checkpointID string, params *adk.ResumeParams, options ...adk.AgentRunOption) (*adk.AsyncIterator[*adk.TypedAgentEvent[*schema.Message]], error) {
	return agent.Runner.ResumeWithParams(ctx, checkpointID, params, options...)
}

type approvalState struct {
	Arguments  string
	ToolCallID string
}

func init() {
	schema.RegisterName[approvalState]("runa.ai.approval_state.v1")
	schema.RegisterName[ApprovalInfo]("runa.ai.approval_info.v1")
	schema.RegisterName[ApprovalDecision]("runa.ai.approval_decision.v1")
	schema.RegisterName[ClientToolInfo]("runa.ai.client_tool_info.v1")
	schema.RegisterName[ClientToolResult]("runa.ai.client_tool_result.v1")
}

type registeredTool struct {
	definition tool.Info
	approval   ApprovalMode
	audit      func(context.Context, AuditRecord) error
	can        func(string) bool

	infoOnce   sync.Once
	cachedInfo *schema.ToolInfo
	infoErr    error
}

func (registered *registeredTool) Info(context.Context) (*schema.ToolInfo, error) {
	registered.infoOnce.Do(func() {
		encoded, err := json.Marshal(registered.definition.InputSchema)
		if err != nil {
			registered.infoErr = err
			return
		}
		var inputSchema einoschema.Schema
		if err := json.Unmarshal(encoded, &inputSchema); err != nil {
			registered.infoErr = err
			return
		}
		registered.cachedInfo = &schema.ToolInfo{
			Name:        registered.definition.Name,
			Desc:        registered.definition.Description,
			ParamsOneOf: schema.NewParamsOneOfByJSONSchema(&inputSchema),
		}
	})
	return registered.cachedInfo, registered.infoErr
}

func (registered *registeredTool) InvokableRun(ctx context.Context, arguments string, _ ...einoTool.Option) (string, error) {
	started := time.Now()
	if registered.can == nil || !registered.can(registered.definition.Permission) {
		err := errors.New("ai: tool permission denied")
		return "", errors.Join(err, registered.recordAudit(ctx, started, json.RawMessage(arguments), false, err))
	}
	state := approvalState{Arguments: arguments, ToolCallID: compose.GetToolCallID(ctx)}
	wasInterrupted, hasState, saved := einoTool.GetInterruptState[approvalState](ctx)
	if wasInterrupted && hasState {
		state = saved
	}
	requiresApproval := registered.definition.Risk == tool.Destructive || (registered.definition.Risk == tool.Write && registered.approval == ApprovalAsk)
	if requiresApproval {
		if !wasInterrupted {
			info := ApprovalInfo{Name: registered.definition.Name, Arguments: arguments, Risk: registered.definition.Risk, ToolCallID: state.ToolCallID}
			return "", einoTool.StatefulInterrupt(ctx, info, state)
		}
		target, hasDecision, decision := einoTool.GetResumeContext[ApprovalDecision](ctx)
		if !target {
			info := ApprovalInfo{Name: registered.definition.Name, Arguments: state.Arguments, Risk: registered.definition.Risk, ToolCallID: state.ToolCallID}
			return "", einoTool.StatefulInterrupt(ctx, info, state)
		}
		if !hasDecision || !decision.Approved {
			err := errors.New("tool call was rejected")
			if auditErr := registered.recordAudit(ctx, started, json.RawMessage(state.Arguments), false, err); auditErr != nil {
				return "", auditErr
			}
			return "{\"error\":\"Tool call was rejected by the reader\"}", nil
		}
		arguments = state.Arguments
	}
	result, err := registered.definition.Invoke(ctx, json.RawMessage(arguments))
	auditErr := registered.recordAudit(ctx, started, json.RawMessage(arguments), err == nil, err)
	return string(result), errors.Join(err, auditErr)
}

func (registered *registeredTool) recordAudit(ctx context.Context, started time.Time, arguments json.RawMessage, success bool, callErr error) error {
	if registered.audit == nil {
		return nil
	}
	record := AuditRecord{
		Name:       registered.definition.Name,
		Permission: registered.definition.Permission,
		Risk:       registered.definition.Risk,
		Arguments:  append(json.RawMessage(nil), arguments...),
		StartedAt:  started,
		Duration:   time.Since(started),
		Success:    success,
	}
	if callErr != nil {
		record.Error = callErr.Error()
	}
	return registered.audit(ctx, record)
}
