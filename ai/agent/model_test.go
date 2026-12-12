package agent

import (
	"context"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/runa/ai/tool"
	einoschema "github.com/eino-contrib/jsonschema"
)

type unusedModel struct{ model.ToolCallingChatModel }

func TestProviderToolAliasesAreValidStableAndCollisionChecked(t *testing.T) {
	name := "shop.order.refund"
	if value := providerName(name); !providerToolName.MatchString(value) || len(value) > 64 || value != providerName(name) || value == providerName("shop_order_refund") {
		t.Fatalf("alias=%q", value)
	}
	registry := tool.NewRegistry()
	if err := registry.Register(tool.Define[struct{}, string]{Name: name, Description: "Refund", Permission: name, Handler: func(context.Context, struct{}) (string, error) { return "done", nil }}); err != nil {
		t.Fatal(err)
	}
	_, err := New(context.Background(), Config{Name: "test", Model: unusedModel{}, Tools: registry, Can: func(string) bool { return true }, ClientTools: []ClientTool{{Name: providerName(name), Description: "Collision", InputSchema: &einoschema.Schema{Type: "object"}}}})
	if err == nil {
		t.Fatal("provider tool name collision was accepted")
	}
}

func TestDynamicToolAliasesAreValidatedBeforeModelCalls(t *testing.T) {
	modelWrapper := &toolNamesModel{base: unusedModel{}}
	const name = "orders.lookup"
	tools := []*schema.ToolInfo{{Name: name}, {Name: providerName(name)}}
	if _, err := modelWrapper.Stream(t.Context(), nil, model.WithTools(tools)); err == nil {
		t.Fatal("ambiguous alias allowed")
	}
	if _, err := modelWrapper.Generate(t.Context(), nil, model.WithTools([]*schema.ToolInfo{nil})); err == nil {
		t.Fatal("nil tool allowed")
	}
}
