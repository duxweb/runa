package ark

import (
	"context"
	"time"

	arkEmbed "github.com/cloudwego/eino-ext/components/embedding/ark"
	arkModel "github.com/cloudwego/eino-ext/components/model/ark"
	"github.com/cloudwego/eino/components/embedding"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
)

// Driver builds Volcengine Ark (Doubao) chat and embedding models.
type Driver struct{}

func (Driver) Name() string { return "ark" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einomodel.ToolCallingChatModel, error) {
	cfg := &arkModel.ChatModelConfig{
		APIKey:      config.APIKey,
		BaseURL:     config.BaseURL,
		Model:       config.Model,
		MaxTokens:   config.MaxTokens,
		Temperature: config.Temperature,
	}
	if config.Timeout > 0 {
		timeout := config.Timeout
		cfg.Timeout = &timeout
	}
	return arkModel.NewChatModel(ctx, cfg)
}

func (Driver) NewEmbedder(ctx context.Context, config ai.ModelConfig) (embedding.Embedder, error) {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return arkEmbed.NewEmbedder(ctx, &arkEmbed.EmbeddingConfig{
		APIKey:  config.APIKey,
		BaseURL: config.BaseURL,
		Model:   config.Model,
		Timeout: &timeout,
	})
}
