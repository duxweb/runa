package deepseek

import (
	"context"

	deepseekModel "github.com/cloudwego/eino-ext/components/model/deepseek"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
)

// Driver builds DeepSeek chat models with native reasoning_content support.
type Driver struct{}

func (Driver) Name() string { return "deepseek" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einomodel.ToolCallingChatModel, error) {
	cfg := &deepseekModel.ChatModelConfig{
		APIKey:  config.APIKey,
		BaseURL: config.BaseURL,
		Model:   config.Model,
		Timeout: config.Timeout,
	}
	if config.MaxTokens != nil {
		cfg.MaxTokens = *config.MaxTokens
	}
	if config.Temperature != nil {
		cfg.Temperature = *config.Temperature
	}
	return deepseekModel.NewChatModel(ctx, cfg)
}
