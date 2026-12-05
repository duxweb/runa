package ollama

import (
	"context"
	"strings"
	"time"

	ollamaEmbed "github.com/cloudwego/eino-ext/components/embedding/ollama"
	ollamaModel "github.com/cloudwego/eino-ext/components/model/ollama"
	"github.com/cloudwego/eino/components/embedding"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
)

const defaultOllamaBaseURL = "http://127.0.0.1:11434"

// Driver builds local/remote Ollama chat and embedding models.
type Driver struct{}

func (Driver) Name() string { return "ollama" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einomodel.ToolCallingChatModel, error) {
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = defaultOllamaBaseURL
	}
	cfg := &ollamaModel.ChatModelConfig{
		BaseURL: baseURL,
		Model:   config.Model,
		Timeout: config.Timeout,
	}
	if config.Temperature != nil || (config.MaxTokens != nil && *config.MaxTokens > 0) {
		opts := &ollamaModel.Options{}
		if config.Temperature != nil {
			opts.Temperature = *config.Temperature
		}
		if config.MaxTokens != nil && *config.MaxTokens > 0 {
			opts.NumPredict = *config.MaxTokens
		}
		cfg.Options = opts
	}
	return ollamaModel.NewChatModel(ctx, cfg)
}

func (Driver) NewEmbedder(ctx context.Context, config ai.ModelConfig) (embedding.Embedder, error) {
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = defaultOllamaBaseURL
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	return ollamaEmbed.NewEmbedder(ctx, &ollamaEmbed.EmbeddingConfig{
		BaseURL: baseURL,
		Model:   config.Model,
		Timeout: timeout,
	})
}
