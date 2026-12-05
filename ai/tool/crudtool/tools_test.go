package crudtool

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/duxweb/runa/ai/tool"
	"github.com/duxweb/runa/auth"
	"github.com/duxweb/runa/auth/middleware"
	"github.com/duxweb/runa/crud"
	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
)

func TestToolsReuseRoutesAndEnforcePermission(t *testing.T) {
	registry := route.New()
	registry.Service(auth.New())
	group := registry.Group("/api").Use(middleware.Use(), middleware.Permission())
	res := resource.New(group, "/orders").Name("shop.order")
	called := 0
	res.List(func(ctx *route.Context, _ *struct{}) (*map[string]any, error) {
		called++
		value := map[string]any{"data": []string{"one"}}
		return &value, nil
	})
	res.Show(func(ctx *route.Context, _ *struct{}) (*map[string]any, error) {
		value := map[string]any{"data": ctx.Param[string]("id")}
		return &value, nil
	})
	definitions, err := Tools(res, crud.ListAction, crud.ShowAction)
	if err != nil {
		t.Fatal(err)
	}
	tools := tool.NewRegistry()
	for _, definition := range definitions {
		if err := tools.Register(definition); err != nil {
			t.Fatal(err)
		}
	}
	list, _ := tools.Get("shop.order.list")
	ctx := auth.WithInfo(context.Background(), &auth.Info{Data: map[string]any{"id": 1, "permissions": []string{"shop.order.list"}}})
	if output, err := list.Invoke(ctx, json.RawMessage("{}")); err != nil || !strings.Contains(string(output), "one") {
		t.Fatalf("list=%s,%v", output, err)
	}
	show, _ := tools.Get("shop.order.show")
	if _, err := show.Invoke(ctx, json.RawMessage("{\"id\":\"7\"}")); err == nil {
		t.Fatal("route permission was bypassed")
	}
	if _, err := list.Invoke(context.Background(), json.RawMessage("{}")); err == nil {
		t.Fatal("anonymous context was accepted")
	}
	if called != 1 {
		t.Fatalf("handler ran %d times", called)
	}
}
