package middleware

import (
	"testing"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/route"
)

func TestRouteSkipPermissionRejectsNonBoolCanMeta(t *testing.T) {
	strRoute := &route.Route{MetaData: core.Map{"can": "users.view"}}
	if routeSkipPermission(strRoute) {
		t.Fatal("non-bool Meta(\"can\", string) must not bypass permission checks")
	}
	trueRoute := &route.Route{MetaData: core.Map{"can": true}}
	if routeSkipPermission(trueRoute) {
		t.Fatal("Meta(\"can\", true) must not skip permission checks")
	}
	falseRoute := &route.Route{MetaData: core.Map{"can": false}}
	if !routeSkipPermission(falseRoute) {
		t.Fatal("Meta(\"can\", false) should skip permission checks")
	}
}
