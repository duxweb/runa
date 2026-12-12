package openai

import (
	"context"
	"net/http"
	"strings"
	"time"

	openaiEmbedding "github.com/cloudwego/eino-ext/components/embedding/openai"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/embedding"
	einomodel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
)

// Driver builds OpenAI-compatible Eino chat models.
type Driver struct{}

func (Driver) Name() string { return "openai" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einomodel.ToolCallingChatModel, error) {
	return openai.NewChatModel(ctx, &openai.ChatModelConfig{
		APIKey:              config.APIKey,
		BaseURL:             config.BaseURL,
		Model:               config.Model,
		HTTPClient:          &http.Client{Timeout: config.Timeout, Transport: chatStreamTransport{base: http.DefaultTransport}},
		MaxCompletionTokens: config.MaxTokens,
		Temperature:         config.Temperature,
	})
}

func (Driver) NewEmbedder(ctx context.Context, config ai.ModelConfig) (embedding.Embedder, error) {
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	native, err := openaiEmbedding.NewEmbedder(ctx, &openaiEmbedding.EmbeddingConfig{APIKey: config.APIKey, Model: config.Model, BaseURL: strings.TrimSuffix(strings.TrimRight(config.BaseURL, "/"), "/embeddings"), HTTPClient: &http.Client{Timeout: timeout, Transport: orderedEmbeddingTransport{base: http.DefaultTransport}}})
	if err != nil {
		return nil, err
	}
	return checkedEmbedder{Embedder: native}, nil
}
