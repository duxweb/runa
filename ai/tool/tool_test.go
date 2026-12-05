package tool

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type refundInput struct {
	OrderID uint64 `json:"order_id"`
}

type refundOutput struct {
	Refunded bool `json:"refunded"`
}

func TestRegisterReflectsSchemasAndInvokesTypedHandler(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(Define[refundInput, refundOutput]{
		Name: "shop.order.refund", Description: "Refund a paid order", Permission: "shop.order.refund", Risk: Write,
		Handler: func(_ context.Context, input refundInput) (refundOutput, error) {
			return refundOutput{Refunded: input.OrderID == 42}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	info, err := registry.Get("shop.order.refund")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mustJSON(t, info.InputSchema)), `"order_id"`) {
		t.Fatalf("input schema = %s", mustJSON(t, info.InputSchema))
	}
	if !strings.Contains(string(mustJSON(t, info.OutputSchema)), `"refunded"`) {
		t.Fatalf("output schema = %s", mustJSON(t, info.OutputSchema))
	}
	result, err := info.Invoke(context.Background(), json.RawMessage(`{"order_id":42}`))
	if err != nil || string(result) != `{"refunded":true}` {
		t.Fatalf("tool result = %s, %v", result, err)
	}
}

func TestInvokeRejectsInvalidInput(t *testing.T) {
	registry := NewRegistry()
	if err := registry.Register(Define[refundInput, refundOutput]{Name: "shop.refund", Description: "Refund", Permission: "shop.refund", Handler: func(context.Context, refundInput) (refundOutput, error) { return refundOutput{}, nil }}); err != nil {
		t.Fatal(err)
	}
	info, _ := registry.Get("shop.refund")
	for _, input := range []string{`{"order_id":1,"extra":true}`, `{"order_id":1} {}`, `{}`} {
		if _, err := info.Invoke(context.Background(), json.RawMessage(input)); err == nil {
			t.Fatalf("accepted input %s", input)
		}
	}
}

func TestRegistryVisibilityAndRemoval(t *testing.T) {
	registry := NewRegistry()
	register := func(name, permission string) {
		t.Helper()
		err := registry.Register(Define[refundInput, refundOutput]{Name: name, Description: name, Permission: permission, Handler: func(context.Context, refundInput) (refundOutput, error) { return refundOutput{}, nil }})
		if err != nil {
			t.Fatal(err)
		}
	}
	register("shop.read", "shop.read")
	register("shop.write", "shop.write")
	visible := registry.Visible(func(permission string) bool { return permission == "shop.read" })
	if len(visible) != 1 || visible[0].Name != "shop.read" {
		t.Fatalf("visible tools = %#v", visible)
	}
	if !registry.Remove("shop.write") {
		t.Fatal("Remove() = false")
	}
	if _, err := registry.Get("shop.write"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get() after removal = %v", err)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	result, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
