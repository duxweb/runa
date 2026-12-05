package gemini

import (
	"context"
	"errors"
	"fmt"

	geminiEmbedding "github.com/cloudwego/eino-ext/components/embedding/gemini"
	geminiModel "github.com/cloudwego/eino-ext/components/model/gemini"
	"github.com/cloudwego/eino/components/embedding"
	einoModel "github.com/cloudwego/eino/components/model"
	"github.com/duxweb/runa/ai"
	"google.golang.org/genai"
)

// Driver builds Gemini chat models through Eino's Gemini component.
type Driver struct{}

func (Driver) Name() string { return "gemini" }

func (Driver) NewChatModel(ctx context.Context, config ai.ModelConfig) (einoModel.ToolCallingChatModel, error) {
	client, err := newClient(ctx, config)
	if err != nil {
		return nil, err
	}
	return geminiModel.NewChatModel(ctx, &geminiModel.Config{
		Client:      client,
		Model:       config.Model,
		MaxTokens:   config.MaxTokens,
		Temperature: config.Temperature,
	})
}

func (Driver) NewEmbedder(ctx context.Context, config ai.ModelConfig) (embedding.Embedder, error) {
	if config.Model == "" {
		return nil, errors.New("gemini embedding: model is required")
	}
	client, err := newClient(ctx, config)
	if err != nil {
		return nil, err
	}
	return &embedder{client: client, model: config.Model}, nil
}

func newClient(ctx context.Context, config ai.ModelConfig) (*genai.Client, error) {
	clientConfig := &genai.ClientConfig{APIKey: config.APIKey, Backend: genai.BackendGeminiAPI}
	if config.BaseURL != "" {
		clientConfig.HTTPOptions.BaseURL = config.BaseURL
	}
	return genai.NewClient(ctx, clientConfig)
}

type embedder struct {
	client *genai.Client
	model  string
}

func (embedder *embedder) EmbedStrings(ctx context.Context, texts []string, options ...embedding.Option) ([][]float64, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	model := embedding.GetCommonOptions(&embedding.Options{Model: &embedder.model}, options...).Model
	if model == nil || *model == "" {
		return nil, errors.New("gemini embedding: model is required")
	}
	taskType := "RETRIEVAL_DOCUMENT"
	if ai.EmbeddingTaskFromOptions(options...) == ai.EmbeddingTaskQuery {
		taskType = "RETRIEVAL_QUERY"
	}
	native, err := geminiEmbedding.NewEmbedder(ctx, &geminiEmbedding.EmbeddingConfig{Client: embedder.client, Model: *model, TaskType: taskType})
	if err != nil {
		return nil, err
	}
	values, err := native.EmbedStrings(ctx, texts, options...)
	if err != nil {
		return nil, err
	}
	if len(values) != len(texts) {
		return nil, fmt.Errorf("gemini embedding: got %d vectors for %d inputs", len(values), len(texts))
	}
	for _, value := range values {
		if len(value) == 0 {
			return nil, errors.New("gemini embedding: response contains an empty vector")
		}
	}
	return values, nil
}
