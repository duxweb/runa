package resource

import (
	"github.com/duxweb/runa/route"
	"testing"
)

func TestResourceUsesCanonicalRouteMetadata(t *testing.T) {
	group := route.NewGroup(route.New(), "/v1").Name("api")
	res := New(group, "/items").Name("items").SkipAuth().SkipPermission()
	handler := func(ctx *route.Context) error { return nil }
	item := res.Handle("GET", "list", "", handler)
	if !item.SkipsAuth() || !item.SkipsPermission() || item.RouteName != res.Permission("list") || res.ActionName("list") != "items.list" {
		t.Fatalf("missing resource defaults: %+v", item)
	}
	optional := res.OptionalAuth().Handle("GET", "preview", "/preview", handler)
	if optional.SkipsAuth() || optional.MetaAs[string]("auth") != "optional" || optional.MetaAs[bool]("skip_auth") {
		t.Fatal("optional route skipped authentication")
	}
	named := New(group, "/roles").Meta("can", "roles.show").Handle("GET", "roles", "", handler)
	if named.SkipsPermission() || named.SkipsAuth() {
		t.Fatal("named permission is protected")
	}
}
