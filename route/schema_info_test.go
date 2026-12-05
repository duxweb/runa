package route

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type embeddedPayload struct {
	Name        string `json:"name" validate:"required" desc:"Display name"`
	Description string `json:"description" desc:"Optional description"`
}

type embeddedUpdateInput struct {
	ID uint64 `param:"id" desc:"Record ID"`
	embeddedPayload
}

func TestTypedSchemaAndInputFlattenEmbeddedStructAndValidateRequired(t *testing.T) {
	schema := TypedSchema[embeddedUpdateInput, map[string]any]()
	if schema.RequestBody == nil {
		t.Fatal("expected request body schema for embedded payload")
	}
	nameProp, ok := schema.RequestBody.Properties["name"]
	if !ok || nameProp.Description != "Display name" {
		t.Fatalf("expected flattened name property with description, got %+v", schema.RequestBody.Properties)
	}
	if !slices.Contains(schema.RequestBody.Required, "name") {
		t.Fatalf("expected validate:\"required\" field in Required, got %+v", schema.RequestBody.Required)
	}
	foundPathID := false
	for _, f := range schema.InputFields {
		if f.Source == "path" && f.Name == "id" {
			foundPathID = true
		}
	}
	if !foundPathID {
		t.Fatalf("expected path param id in InputFields, got %+v", schema.InputFields)
	}

	reg := New()
	var got embeddedUpdateInput
	Put[embeddedUpdateInput, map[string]any](reg, "/items/{id}", func(_ *Context, in *embeddedUpdateInput) (*map[string]any, error) {
		got = *in
		out := map[string]any{"id": in.ID, "name": in.Name}
		return &out, nil
	})

	req := httptest.NewRequest(http.MethodPut, "/items/42", strings.NewReader(`{"name":"Alpha","description":"Test"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got.ID != 42 || got.Name != "Alpha" || got.Description != "Test" {
		t.Fatalf("unexpected bound input: %+v", got)
	}
}
