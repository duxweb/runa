package crud

import (
	"reflect"
	"strings"

	"github.com/duxweb/runa/core"
)

func normalizeTreeOptions(options TreeOptions) TreeOptions {
	if options.ID == "" {
		options.ID = "id"
	}
	if options.ParentID == "" {
		options.ParentID = "parent_id"
	}
	if options.Children == "" {
		options.Children = "children"
	}
	return options
}

func treeItems(items []any, options TreeOptions) []any {
	options = normalizeTreeOptions(options)
	nodes := make([]core.Map, 0, len(items))
	byID := make(map[string]core.Map, len(items))
	for _, item := range items {
		node := mapFromItem(item)
		node[options.Children] = []any{}
		id := valueString(node[options.ID])
		nodes = append(nodes, node)
		if id != "" {
			byID[id] = node
		}
	}
	parentOf := make(map[string]string, len(nodes))
	roots := make([]any, 0, len(nodes))
	for _, node := range nodes {
		id := valueString(node[options.ID])
		parentID := valueString(node[options.ParentID])
		if parentID == "" || parentID == "0" || parentID == id {
			roots = append(roots, node)
			continue
		}
		parent := byID[parentID]
		if parent == nil || createsTreeCycle(id, parentID, parentOf) {
			roots = append(roots, node)
			continue
		}
		if id != "" {
			parentOf[id] = parentID
		}
		children, _ := parent[options.Children].([]any)
		parent[options.Children] = append(children, node)
	}
	return roots
}

func createsTreeCycle(id string, parentID string, parentOf map[string]string) bool {
	if id == "" {
		return false
	}
	for cursor := parentID; cursor != ""; cursor = parentOf[cursor] {
		if cursor == id {
			return true
		}
	}
	return false
}

func mapFromItem(item any) core.Map {
	if item == nil {
		return core.Map{}
	}
	if value, ok := item.(core.Map); ok {
		return core.CloneMap(value)
	}
	if value, ok := item.(map[string]any); ok {
		return core.CloneMap(core.Map(value))
	}
	reflected := reflect.ValueOf(item)
	for reflected.Kind() == reflect.Pointer {
		if reflected.IsNil() {
			return core.Map{}
		}
		reflected = reflected.Elem()
	}
	if reflected.Kind() != reflect.Struct {
		return core.Map{"value": item}
	}
	output := make(core.Map)
	populateStructMap(reflected, output)
	return output
}

func populateStructMap(reflected reflect.Value, output core.Map) {
	reflectedType := reflected.Type()
	embedded := make([]reflect.Value, 0)
	for i := 0; i < reflected.NumField(); i++ {
		field := reflectedType.Field(i)
		if field.Anonymous && field.Tag.Get("json") == "" {
			fieldVal := reflected.Field(i)
			for fieldVal.Kind() == reflect.Pointer {
				if fieldVal.IsNil() {
					fieldVal = reflect.Value{}
					break
				}
				fieldVal = fieldVal.Elem()
			}
			if fieldVal.IsValid() && fieldVal.Kind() == reflect.Struct {
				embedded = append(embedded, fieldVal)
				continue
			}
		}
		if field.PkgPath != "" {
			continue
		}
		name := fieldJSONName(field)
		if name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		if _, exists := output[name]; !exists {
			output[name] = reflected.Field(i).Interface()
		}
	}
	for _, fieldVal := range embedded {
		populateStructMap(fieldVal, output)
	}
}

func valueString(value any) string {
	if value == nil {
		return ""
	}
	return core.Cast[string](value)
}

func fieldJSONName(field reflect.StructField) string {
	value := field.Tag.Get("json")
	if value == "" {
		return ""
	}
	return strings.Split(value, ",")[0]
}
