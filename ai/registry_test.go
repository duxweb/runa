package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/cloudwego/eino/components/embedding"
	"github.com/cloudwego/eino/components/model"
)

type testDriver struct {
	config ModelConfig
}

type testEmbeddingDriver struct{}

func (testEmbeddingDriver) Name() string { return "test" }
func (testEmbeddingDriver) NewEmbedder(_ context.Context, _ ModelConfig) (embedding.Embedder, error) {
	return embeddingFunc(func(_ context.Context, texts []string, _ ...embedding.Option) ([][]float64, error) {
		return make([][]float64, len(texts)), nil
	}), nil
}

type embeddingFunc func(context.Context, []string, ...embedding.Option) ([][]float64, error)

func (function embeddingFunc) EmbedStrings(ctx context.Context, texts []string, options ...embedding.Option) ([][]float64, error) {
	return function(ctx, texts, options...)
}

func (driver *testDriver) Name() string { return "test" }
func (driver *testDriver) NewChatModel(_ context.Context, config ModelConfig) (model.ToolCallingChatModel, error) {
	driver.config = config
	return nil, nil
}

func TestRegistryBuildsConfiguredModelAndRejectsDuplicate(t *testing.T) {
	registry := NewRegistry()
	driver := &testDriver{}
	if err := registry.RegisterDriver(driver); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterDriver(driver); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate registration = %v", err)
	}
	config := ModelConfig{Protocol: "test", Model: "example-model", APIKey: "secret"}
	if _, err := registry.NewChatModel(context.Background(), config); err != nil {
		t.Fatal(err)
	}
	if driver.config.Model != config.Model || driver.config.APIKey != config.APIKey {
		t.Fatalf("driver config = %#v", driver.config)
	}
	if !registry.RemoveDriver("test") || registry.RemoveDriver("test") {
		t.Fatal("RemoveDriver did not report registration state")
	}
}

func TestRegistryRejectsUnknownDriverAndMissingModel(t *testing.T) {
	registry := NewRegistry()
	if _, err := registry.NewChatModel(context.Background(), ModelConfig{Protocol: "missing", Model: "x"}); !errors.Is(err, ErrDriverNotFound) {
		t.Fatalf("unknown driver = %v", err)
	}
	if _, err := registry.NewChatModel(context.Background(), ModelConfig{Protocol: "missing"}); err == nil {
		t.Fatal("missing model name was accepted")
	}
}

func TestRegistryBuildsEmbeddingAndRejectsDuplicate(t *testing.T) {
	registry := NewRegistry()
	driver := testEmbeddingDriver{}
	if err := registry.RegisterEmbeddingDriver(driver); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterEmbeddingDriver(driver); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate embedding driver = %v", err)
	}
	if _, err := registry.NewEmbedder(context.Background(), ModelConfig{Protocol: "test", Model: "embed-v1"}); err != nil {
		t.Fatal(err)
	}
	if !registry.RemoveEmbeddingDriver("test") || registry.RemoveEmbeddingDriver("test") {
		t.Fatal("RemoveEmbeddingDriver did not report registration state")
	}
}
