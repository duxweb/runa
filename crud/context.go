package crud

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/crud/filter"
	"github.com/duxweb/runa/route"
)

// Context is the current CRUD action context.
type Context[Model any] struct {
	*route.Context

	Action Action
	Model  *Model
	Data   core.Map

	options    builderOptions
	dataScoped bool
	filtered   bool
	dirty      []string
	filters    []filter.Value
	listModels []*Model
	page       core.PageRequest
}

func newContext[Model any](ctx *route.Context, action Action, options builderOptions) *Context[Model] {
	if options.key == "" {
		options.key = "id"
	}
	if options.pageFields.Page == "" {
		options.pageFields.Page = "page"
	}
	if options.pageFields.PageSize == "" {
		options.pageFields.PageSize = "page_size"
	}
	if options.scrollFields.Cursor == "" {
		options.scrollFields.Cursor = "cursor"
	}
	if options.scrollFields.Limit == "" {
		options.scrollFields.Limit = "limit"
	}
	if options.pagination == "" {
		options.pagination = PageMode
	}
	if options.pageSize <= 0 {
		options.pageSize = 20
	}
	if options.pageMax <= 0 {
		options.pageMax = 100
	}
	return &Context[Model]{
		Context: ctx,
		Action:  action,
		Data:    make(core.Map),
		options: options,
	}
}

// Set stores shared CRUD context data.
func (c *Context[Model]) Set(key string, value any) {
	c.Data[key] = value
}

// Get reads shared CRUD context data cast to T.
func (c *Context[Model]) Get[T any](key string, defaults ...T) T {
	return core.Cast[T](c.Data[key], defaults...)
}

// Has reports whether shared CRUD context data exists.
func (c *Context[Model]) Has(key string) bool {
	_, ok := c.Data[key]
	return ok
}

// HasDataScope reports whether this request is subject to a builder data scope.
func (c *Context[Model]) HasDataScope() bool { return c.dataScoped }

// Tree returns the configured tree options when tree list output is enabled.
func (c *Context[Model]) Tree() *TreeOptions {
	if c.options.tree == nil {
		return nil
	}
	copy := normalizeTreeOptions(*c.options.tree)
	return &copy
}

// Filtered reports whether the list request has active request filters or custom query filtering.
func (c *Context[Model]) Filtered() bool {
	return c.filtered || len(c.Filters()) > 0
}

// MarkFiltered marks the list request as filtered by a custom query hook (e.g. search or range).
func (c *Context[Model]) MarkFiltered() {
	c.filtered = true
}

// Pagination returns the current list pagination mode.
func (c *Context[Model]) Pagination() PaginationMode { return c.options.pagination }

// Page returns current page request.
func (c *Context[Model]) Page() core.PageRequest {
	result, _ := c.checkedPage()
	return result
}

func (c *Context[Model]) checkedPage() (core.PageRequest, error) {
	if c.page.Limit > 0 {
		return c.page, nil
	}
	page, err := strconv.Atoi(c.Query[string](c.options.pageFields.Page))
	if err != nil && page > 0 {
		return core.PageRequest{}, c.Error(http.StatusBadRequest, "Page is too large. Use cursor pagination.")
	}
	if page <= 0 {
		page = 1
	}
	size := c.Query[int](c.options.pageFields.PageSize, c.options.pageSize)
	if size <= 0 {
		size = c.options.pageSize
	}
	if c.options.pageMax > 0 && size > c.options.pageMax {
		size = c.options.pageMax
	}

	maxOffset := c.options.pageOffsetMax
	if maxOffset <= 0 {
		maxOffset = 10000
	}
	if page-1 > maxOffset/size {
		return core.PageRequest{}, c.Error(http.StatusBadRequest, "Page offset exceeds the limit. Use cursor pagination.")
	}
	c.page = core.PageRequest{Page: page, PageSize: size, Offset: (page - 1) * size, Limit: size}
	return c.page, nil
}

// Scroll returns current scroll request.
func (c *Context[Model]) Scroll() core.ScrollRequest {
	limit := c.Query[int](c.options.scrollFields.Limit, c.options.scrollLimit)
	if limit <= 0 {
		limit = c.options.scrollLimit
	}
	if limit <= 0 {
		limit = 20
	}
	if c.options.scrollMax > 0 && limit > c.options.scrollMax {
		limit = c.options.scrollMax
	}
	if c.options.scrollMax <= 0 && limit > 100 {
		limit = 100
	}
	return core.ScrollRequest{Cursor: c.Query[string](c.options.scrollFields.Cursor), Limit: limit}
}

// Sort returns parsed sort orders.
func (c *Context[Model]) Sort() []SortOrder {
	var items []SortOrder
	seen := make(map[string]bool)
	add := func(item SortOrder) {
		if item.Field == "" {
			item.Field = item.Name
		}
		key := strings.ToLower(item.Field)
		if key != "" && !seen[key] {
			seen[key] = true
			items = append(items, item)
		}
	}
	if raw := c.Query[string]("sort"); raw != "" {
		allowed := make(map[string]string, len(c.options.sortFields))
		for _, field := range c.options.sortFields {
			allowed[field.Name] = field.Field
		}
		for part := range strings.SplitSeq(raw, ",") {
			name, desc := strings.CutPrefix(strings.TrimSpace(part), "-")
			if target, ok := allowed[name]; ok {
				direction := "asc"
				if desc {
					direction = "desc"
				}
				add(SortOrder{Name: name, Field: target, Direction: direction})
			}
		}
	}
	for _, field := range c.options.sortFields {
		direction := strings.ToLower(c.Query[string](field.Name + "_sort"))
		if direction == "asc" || direction == "desc" {
			add(SortOrder{Name: field.Name, Field: field.Field, Direction: direction})
		}
	}
	for _, item := range c.options.sort {
		add(item)
	}
	return items
}

// Filters returns parsed filter values.
func (c *Context[Model]) Filters() []filter.Value {
	if c.filters != nil {
		return append([]filter.Value(nil), c.filters...)
	}
	items := make([]filter.Value, 0, len(c.options.filters))
	for _, item := range c.options.filters {
		value := c.Query[string](item.Name)
		if item.Operator == filter.InOp || item.Operator == filter.BetweenOp {
			values := c.QueryValues(item.Name)
			if len(values) == 0 {
				values = c.QueryValues(item.Name + "[]")
			}
			value = strings.Join(values, ",")
		}
		if value == "" {
			continue
		}
		parsed, ok := item.ParseOK(value)
		if !ok {
			continue
		}
		items = append(items, parsed)
	}
	c.filters = items
	return append([]filter.Value(nil), c.filters...)
}

// ListModels returns a read-only view of the current page during list
// transformation. Callers must not modify the slice or its models.
func (c *Context[Model]) ListModels() []*Model { return c.listModels }

// Relations returns configured relation preload hints.
func (c *Context[Model]) Relations() []Relation {
	return append([]Relation(nil), c.options.relations...)
}

// Key returns the configured model key path parameter name.
func (c *Context[Model]) Key() string {
	if c.options.key == "" {
		return "id"
	}
	return c.options.key
}

// Dirty returns model fields assigned by Formatter.
func (c *Context[Model]) Dirty() []string {
	return append([]string(nil), c.dirty...)
}

// IsDirty reports whether a model field was assigned by Formatter.
func (c *Context[Model]) IsDirty(field string) bool {
	for _, item := range c.dirty {
		if item == field {
			return true
		}
	}
	return false
}

func (c *Context[Model]) markDirty(field string) {
	if field == "" || c.IsDirty(field) {
		return
	}
	c.dirty = append(c.dirty, field)
}
