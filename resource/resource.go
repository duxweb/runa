package resource

import (
	"strings"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/route"
)

// Resource groups route actions under a resource path and metadata.
type Resource struct {
	group       *route.Group
	path        string
	name        string
	summary     string
	description string
	tags        []string
	security    []route.Security
	docNames    []string
	skipDoc     bool
	middleware  []route.Middleware
	meta        core.Map
	flags       core.Map
	routes      map[string]*route.Route
}

// New creates a resource under a route group.
func New(group *route.Group, path string) *Resource {
	return &Resource{
		group:  group,
		path:   route.CleanPath(path),
		meta:   make(core.Map),
		flags:  make(core.Map),
		routes: make(map[string]*route.Route),
	}
}

// RouteGroup returns the underlying route group.
func (res *Resource) RouteGroup() *route.Group { return res.group }

// Path returns the resource base path.
func (res *Resource) Path() string { return res.path }

// Name sets the resource name prefix.
func (res *Resource) Name(name string) *Resource {
	res.name = strings.Trim(name, ".")
	return res
}

// NameValue returns the resource name.
func (res *Resource) NameValue() string { return res.name }

// ActionName returns the permission suffix before the route group prefix.
func (res *Resource) ActionName(action string) string { return joinName(res.name, action) }

// Permission returns the full route name used for an action permission.
func (res *Resource) Permission(action string) string {
	if res.group == nil {
		return joinName(res.name, action)
	}
	return joinName(joinName(res.group.NameValue(), res.name), action)
}

// Summary sets the resource summary.
func (res *Resource) Summary(value string) *Resource {
	res.summary = value
	return res
}

// SummaryValue returns the resource summary.
func (res *Resource) SummaryValue() string { return res.summary }

// Description sets the resource description.
func (res *Resource) Description(value string) *Resource {
	res.description = value
	return res
}

// Tags sets default route tags.
func (res *Resource) Tags(values ...string) *Resource {
	res.tags = append([]string(nil), values...)
	return res
}

// Security sets default route security.
func (res *Resource) Security(values ...route.Security) *Resource {
	res.security = append([]route.Security(nil), values...)
	return res
}

// Doc sets OpenAPI document domains for this resource.
func (res *Resource) Doc(names ...string) *Resource {
	res.docNames = append([]string(nil), names...)
	res.skipDoc = false
	return res
}

// SkipDoc excludes this resource from OpenAPI documents.
func (res *Resource) SkipDoc() *Resource {
	res.docNames = nil
	res.skipDoc = true
	return res
}

// Use appends default route middleware.
func (res *Resource) Use(middleware ...route.Middleware) *Resource {
	res.middleware = append(res.middleware, middleware...)
	return res
}

// Meta sets default route metadata.
func (res *Resource) Meta(key string, value any) *Resource {
	res.meta[key] = value
	return res
}

// SkipAuth marks resource routes as skipping auth middleware.
func (res *Resource) SkipAuth() *Resource {
	delete(res.flags, "optional_auth")
	res.flags["skip_auth"] = true
	return res
}

// OptionalAuth marks resource routes as optional auth.
func (res *Resource) OptionalAuth() *Resource {
	delete(res.flags, "skip_auth")
	res.flags["optional_auth"] = true
	return res
}

// SkipPermission marks resource routes as skipping permission middleware.
func (res *Resource) SkipPermission() *Resource {
	res.flags["skip_permission"] = true
	return res
}

// Route returns a registered action route.
func (res *Resource) Route(name string) *route.Route {
	return res.routes[name]
}

// ApplyTo applies resource defaults to a route registered by an adapter such
// as CRUD. It preserves the route group's path and middleware.
func (res *Resource) ApplyTo(action string, item *route.Route) {
	res.apply(action, item)
}

// Handle registers an untyped action with the same metadata as typed actions.
func (res *Resource) Handle(method string, action string, path string, handler route.Handler) *route.Route {
	fullPath := route.JoinPath(res.path, path)
	item := res.group.Handle(method, fullPath, handler)
	res.apply(action, item)
	return item
}

func (res *Resource) apply(action string, item *route.Route) {
	name := res.ActionName(action)
	if name != "" {
		item.Name(name)
	}
	if res.summary != "" {
		item.Summary(defaultSummary(res.summary, action))
	}
	if res.description != "" {
		item.Description(res.description)
	}
	if len(res.tags) > 0 {
		item.Tags(res.tags...)
	}
	if len(res.security) > 0 {
		values := make([]string, 0, len(res.security))
		for _, security := range res.security {
			values = append(values, string(security))
		}
		item.Security(values...)
	}
	if res.skipDoc {
		item.SkipDoc()
	} else if len(res.docNames) > 0 {
		item.Doc(res.docNames...)
	}
	if len(res.middleware) > 0 {
		item.Use(res.middleware...)
	}
	for key, value := range res.meta {
		item.Meta(key, value)
	}
	for key, value := range res.flags {
		item.Meta(key, value)
	}
	// Keep legacy flags for introspection and use the canonical route metadata
	// consumed by authentication, permission discovery and process plugins.
	if res.flags["skip_auth"] == true {
		item.SkipAuth()
	} else if res.flags["optional_auth"] == true {
		item.OptionalAuth()
	}
	if res.flags["skip_permission"] == true {
		item.SkipPermission()
	}
	item.Meta("resource", res.name)
	item.Meta("action", action)
	res.routes[action] = item
}

func defaultSummary(summary string, action string) string {
	switch action {
	case "list":
		return "List " + summary
	case "show":
		return "Show " + summary
	case "create":
		return "Create " + summary
	case "edit":
		return "Edit " + summary
	case "store":
		return "Save " + summary
	case "delete":
		return "Delete " + summary
	case "restore":
		return "Restore " + summary
	case "destroy":
		return "Permanently delete " + summary
	case "import":
		return "Import " + summary
	case "export":
		return "Export " + summary
	case "batch":
		return "Batch update " + summary
	default:
		return summary
	}
}

func joinName(prefix string, name string) string {
	prefix = strings.Trim(prefix, ".")
	name = strings.Trim(name, ".")
	if prefix == "" {
		return name
	}
	if name == "" {
		return prefix
	}
	return prefix + "." + name
}
