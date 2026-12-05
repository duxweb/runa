package tool

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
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

type embeddedBase struct {
	TenantID string `json:"tenant_id" jsonschema:"description=Tenant identifier,minLength=2,maxLength=64"`
}

type recursiveNode struct {
	Name     string         `json:"name"`
	Children *recursiveNode `json:"children,omitempty"`
}

type richSchemaInput struct {
	embeddedBase
	Title     string            `json:"title" jsonschema:"description=Item title,minLength=1,maxLength=100,default=untitled"`
	Count     int               `json:"count,omitempty" jsonschema:"required,minimum=1,maximum=100,default=10"`
	Role      string            `json:"role" jsonschema:"enum=admin,enum=editor,enum=viewer"`
	Tags      []string          `json:"tags,omitempty"`
	Coords    [2]float64        `json:"coords,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
	Meta      map[string]any    `json:"meta,omitempty"`
	CreatedAt *time.Time        `json:"created_at,omitempty"`
	Payload   json.RawMessage   `json:"payload,omitempty"`
	Tree      *recursiveNode    `json:"tree,omitempty"`
	Ignored   string            `json:"-"`
	secret    string
}

func TestReflectSchemaHandlesRichTypesAndTags(t *testing.T) {
	schema := reflectSchemaFor[richSchemaInput]()
	if schema.Version != SchemaVersion {
		t.Fatalf("version = %q, want %q", schema.Version, SchemaVersion)
	}
	if schema.Type != "object" {
		t.Fatalf("type = %q", schema.Type)
	}
	if schema.AdditionalProperties != false {
		t.Fatalf("additionalProperties = %#v, want false", schema.AdditionalProperties)
	}
	if _, ok := schema.Properties["Ignored"]; ok {
		t.Fatal("json:\"-\" field should be excluded")
	}
	if _, ok := schema.Properties["secret"]; ok {
		t.Fatal("unexported field should be excluded")
	}
	// Embedded struct field promoted
	tenant := schema.Properties["tenant_id"]
	if tenant == nil || tenant.Type != "string" || tenant.Description != "Tenant identifier" || tenant.MinLength == nil || *tenant.MinLength != 2 || tenant.MaxLength == nil || *tenant.MaxLength != 64 {
		t.Fatalf("tenant_id schema = %#v", tenant)
	}
	// Required: tenant_id, title, count (forced via jsonschema:"required"), role
	for _, req := range []string{"tenant_id", "title", "count", "role"} {
		if !slices.Contains(schema.Required, req) {
			t.Fatalf("required %v missing %q", schema.Required, req)
		}
	}
	if slices.Contains(schema.Required, "tags") {
		t.Fatalf("omitempty field tags should not be required: %v", schema.Required)
	}
	count := schema.Properties["count"]
	if count == nil || count.Type != "integer" || count.Minimum == nil || *count.Minimum != 1 || count.Maximum == nil || *count.Maximum != 100 || count.Default != int64(10) {
		t.Fatalf("count schema = %#v", count)
	}
	role := schema.Properties["role"]
	if role == nil || len(role.Enum) != 3 {
		t.Fatalf("role schema = %#v", role)
	}
	if tags := schema.Properties["tags"]; tags == nil || tags.Type != "array" || tags.Items == nil || tags.Items.Type != "string" {
		t.Fatalf("tags schema = %#v", tags)
	}
	if coords := schema.Properties["coords"]; coords == nil || coords.Type != "array" || coords.Items == nil || coords.Items.Type != "number" {
		t.Fatalf("coords schema = %#v", coords)
	}
	if labels := schema.Properties["labels"]; labels == nil || labels.Type != "object" {
		t.Fatalf("labels schema = %#v", labels)
	}
	if meta := schema.Properties["meta"]; meta == nil || meta.AdditionalProperties != true {
		t.Fatalf("meta schema = %#v", meta)
	}
	if created := schema.Properties["created_at"]; created == nil || created.Type != "string" || created.Format != "date-time" {
		t.Fatalf("created_at schema = %#v", created)
	}
	if payload := schema.Properties["payload"]; payload == nil || payload.Type != "" {
		t.Fatalf("payload schema = %#v", payload)
	}
	if tree := schema.Properties["tree"]; tree == nil || tree.Type != "object" || tree.Properties["children"] == nil || tree.Properties["children"].Type != "object" {
		t.Fatalf("recursive tree schema = %#v", tree)
	}

	// Verify it compiles and validates with santhosh-tekuri/jsonschema/v6
	registry := NewRegistry()
	if err := registry.Register(Define[richSchemaInput, refundOutput]{
		Name:        "rich.tool",
		Description: "Rich schema tool",
		Permission:  "rich.tool",
		Handler: func(_ context.Context, input richSchemaInput) (refundOutput, error) {
			return refundOutput{Refunded: input.Count > 0}, nil
		},
	}); err != nil {
		t.Fatal(err)
	}
	info, err := registry.Get("rich.tool")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := info.Invoke(context.Background(), json.RawMessage(`{"tenant_id":"t1","title":"ok","count":5,"role":"admin"}`)); err != nil {
		t.Fatalf("valid rich input rejected: %v", err)
	}
	// Reject invalid enum and out-of-range minimum
	if _, err := info.Invoke(context.Background(), json.RawMessage(`{"tenant_id":"t1","title":"ok","count":5,"role":"root"}`)); err == nil {
		t.Fatal("expected invalid enum to fail validation")
	}
	if _, err := info.Invoke(context.Background(), json.RawMessage(`{"tenant_id":"t1","title":"ok","count":0,"role":"admin"}`)); err == nil {
		t.Fatal("expected count < minimum to fail validation")
	}
}
