package qwen

import (
	"context"
	"time"

	dashscopeEmbed "github.com/cloudwego/eino-ext/components/embedding/dashscope"
	qwenModel "github.com/cloudwego/eino-ext/components/model/qwen"
	"github.com/cloudwego/eino/components/embedding"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
)

// Driver builds Alibaba Qwen / DashScope chat and embedding models.
type Driver struct{}

func (Driver) Name() string { return "qwen" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einomodel.ToolCallingChatModel, error) {
	return qwenModel.NewChatModel(ctx, &qwenModel.ChatModelConfig{
		APIKey:      config.APIKey,
		BaseURL:     config.BaseURL,
		Model:       config.Model,
		Timeout:     config.Timeout,
		MaxTokens:   config.MaxTokens,
		Temperature: config.Temperature,
	})
}

func (Driver) NewEmbedder(ctx context.Context, config ai.ModelConfig) (embedding.Embedder, error) {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return dashscopeEmbed.NewEmbedder(ctx, &dashscopeEmbed.EmbeddingConfig{
		APIKey:  config.APIKey,
		Model:   config.Model,
		Timeout: timeout,
	})
}
