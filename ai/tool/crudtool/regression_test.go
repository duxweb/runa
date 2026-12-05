package crudtool

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/duxweb/runa/auth"
	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/crud"
	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
)

func TestCrudToolRejectsDotDotIDAndOmitsNilBody(t *testing.T) {
	reg := route.New()
	res := resource.New(reg.RouteGroup(), "items")
	var gotContentType string
	var gotBodyLen int64
	res.RouteGroup().Get("/items", func(c *route.Context) error {
		gotContentType = c.Request().Header.Get("Content-Type")
		gotBodyLen = c.Request().ContentLength
		return c.JSON(core.Map{"ok": true})
	}).Name(res.Permission(string(crud.ListAction)))
	res.RouteGroup().Get("/items/{id}", func(c *route.Context) error {
		return c.JSON(core.Map{"id": c.Param[string]("id")})
	}).Name(res.Permission(string(crud.ShowAction)))

	defs, err := Tools(res, crud.ListAction, crud.ShowAction)
	if err != nil {
		t.Fatalf("Tools: %v", err)
	}
	ctx := auth.WithInfo(context.Background(), &auth.Info{Method: auth.MethodJWT, Data: core.Map{"sub": "1"}})

	// Nil Data on GET must omit Content-Type and body.
	if _, err := defs[0].Handler(ctx, Input{}); err != nil {
		t.Fatalf("list handler: %v", err)
	}
	if gotContentType != "" {
		t.Fatalf("expected empty Content-Type on nil Data, got %q", gotContentType)
	}
	if gotBodyLen > 0 {
		t.Fatalf("expected empty body on nil Data, got length %d", gotBodyLen)
	}

	// "." and ".." must be rejected.
	for _, badID := range []string{".", ".."} {
		if _, err := defs[1].Handler(ctx, Input{ID: badID}); err == nil {
			t.Fatalf("expected error for ID %q", badID)
		}
	}
	raw, err := defs[1].Handler(ctx, Input{ID: "42"})
	if err != nil {
		t.Fatalf("valid show failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil || out["id"] != "42" {
		t.Fatalf("unexpected output: %s err=%v", string(raw), err)
	}
}
