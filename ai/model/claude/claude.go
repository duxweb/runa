package claude

import (
	"context"

	claudeModel "github.com/cloudwego/eino-ext/components/model/claude"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
)

// Driver builds Claude chat models through Eino's Claude component.
type Driver struct{}

func (Driver) Name() string { return "anthropic" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einoModel.ToolCallingChatModel, error) {
	maxTokens := 4096
	if config.MaxTokens != nil {
		maxTokens = *config.MaxTokens
	}
	var baseURL *string
	if config.BaseURL != "" {
		baseURL = &config.BaseURL
	}
	return claudeModel.NewChatModel(ctx, &claudeModel.Config{
		APIKey:         config.APIKey,
		BaseURL:        baseURL,
		Model:          config.Model,
		MaxTokens:      maxTokens,
		Temperature:    config.Temperature,
		RequestTimeout: config.Timeout,
	})
}
