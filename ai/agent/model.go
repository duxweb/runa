package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

var providerToolName = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

// toolNamesModel keeps route-based names in Eino while adapting provider names.
type toolNamesModel struct {
	base  model.BaseChatModel
	bound []*schema.ToolInfo
}

func providerName(name string) string {
	if providerToolName.MatchString(name) {
		return name
	}
	hash := sha256.Sum256([]byte(name))
	prefix := strings.Map(func(char rune) rune {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || char == '_' || char == '-' {
			return char
		}
		return '_'
	}, name)
	if len(prefix) > 45 {
		prefix = prefix[:45]
	}
	return prefix + "_" + hex.EncodeToString(hash[:8])
}

func (wrapper *toolNamesModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return &toolNamesModel{base: wrapper.base, bound: slices.Clone(tools)}, nil
}

func (wrapper *toolNamesModel) prepare(input []*schema.Message, options []model.Option) ([]*schema.Message, []model.Option, map[string]string, error) {
	common := model.GetCommonOptions(&model.Options{}, options...)
	tools := common.Tools
	if tools == nil {
		tools = wrapper.bound
	}
	names := make(map[string]string)
	mapped := make([]*schema.ToolInfo, len(tools))
	for index, tool := range tools {
		if tool == nil || tool.Name == "" {
			return nil, nil, nil, errors.New("ai: tool name is required")
		}
		copied := *tool
		copied.Name = providerName(tool.Name)
		if original, ok := names[copied.Name]; ok && original != tool.Name {
			return nil, nil, nil, fmt.Errorf("ai: provider tool name collision between %s and %s", original, tool.Name)
		}
		names[copied.Name] = tool.Name
		mapped[index] = &copied
	}
	opts := append([]model.Option(nil), options...)
	if tools != nil {
		opts = append(opts, model.WithTools(mapped))
	}
	if common.ToolChoice != nil && common.AllowedToolNames != nil {
		allowed := make([]string, len(common.AllowedToolNames))
		for i, name := range common.AllowedToolNames {
			allowed[i] = providerName(name)
		}
		opts = append(opts, model.WithToolChoice(*common.ToolChoice, allowed...))
	}
	messages := make([]*schema.Message, len(input))
	for index, message := range input {
		messages[index] = renameMessage(message, providerName)
	}
	return messages, opts, names, nil
}

func renameMessage(message *schema.Message, rename func(string) string) *schema.Message {
	if message == nil {
		return nil
	}
	copied := *message
	copied.ToolCalls = append([]schema.ToolCall(nil), message.ToolCalls...)
	for index := range copied.ToolCalls {
		if copied.ToolCalls[index].Function.Name != "" {
			copied.ToolCalls[index].Function.Name = rename(copied.ToolCalls[index].Function.Name)
		}
	}
	if copied.ToolName != "" {
		copied.ToolName = rename(copied.ToolName)
	}
	return &copied
}

func (wrapper *toolNamesModel) Generate(ctx context.Context, input []*schema.Message, options ...model.Option) (*schema.Message, error) {
	messages, opts, names, err := wrapper.prepare(input, options)
	if err != nil {
		return nil, err
	}
	output, err := wrapper.base.Generate(ctx, messages, opts...)
	return restoreMessage(output, names), err
}

func restoreMessage(msg *schema.Message, names map[string]string) *schema.Message {
	return renameMessage(msg, func(name string) string {
		if original := names[name]; original != "" {
			return original
		}
		return name
	})
}

func (wrapper *toolNamesModel) Stream(ctx context.Context, input []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	messages, opts, names, err := wrapper.prepare(input, options)
	if err != nil {
		return nil, err
	}
	output, err := wrapper.base.Stream(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	if output == nil {
		return nil, errors.New("ai: model returned an empty stream")
	}
	return schema.StreamReaderWithConvert(output, func(msg *schema.Message) (*schema.Message, error) {
		return restoreMessage(msg, names), nil
	}), nil
}
