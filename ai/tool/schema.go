package tool

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"time"
)

// SchemaVersion is the JSON Schema Draft 2020-12 meta-schema URI.
const SchemaVersion = "https://json-schema.org/draft/2020-12/schema"

// Schema represents a JSON Schema Draft 2020-12 document.
type Schema struct {
	Version              string             `json:"$schema,omitempty"`
	Type                 string             `json:"type,omitempty"`
	Title                string             `json:"title,omitempty"`
	Description          string             `json:"description,omitempty"`
	Format               string             `json:"format,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	AdditionalProperties any                `json:"additionalProperties,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	Enum                 []any              `json:"enum,omitempty"`
	Default              any                `json:"default,omitempty"`
	Minimum              *float64           `json:"minimum,omitempty"`
	Maximum              *float64           `json:"maximum,omitempty"`
	MinLength            *uint64            `json:"minLength,omitempty"`
	MaxLength            *uint64            `json:"maxLength,omitempty"`
	MinItems             *uint64            `json:"minItems,omitempty"`
	MaxItems             *uint64            `json:"maxItems,omitempty"`
	Pattern              string             `json:"pattern,omitempty"`
}

var (
	timeType       = reflect.TypeOf(time.Time{})
	rawMessageType = reflect.TypeOf(json.RawMessage{})
)

// ReflectSchema generates a JSON Schema Draft 2020-12 document for v.
func ReflectSchema(v any) *Schema {
	schema := reflectType(reflect.TypeOf(v), make(map[reflect.Type]bool))
	schema.Version = SchemaVersion
	return schema
}

func reflectSchemaFor[T any]() *Schema {
	schema := reflectType(reflect.TypeFor[T](), make(map[reflect.Type]bool))
	schema.Version = SchemaVersion
	return schema
}

func reflectType(t reflect.Type, seen map[reflect.Type]bool) *Schema {
	if t == nil {
		return &Schema{}
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == timeType {
		return &Schema{Type: "string", Format: "date-time"}
	}
	if t == rawMessageType {
		return &Schema{}
	}
	if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
		return &Schema{Type: "string", Format: "byte"}
	}
	switch t.Kind() {
	case reflect.Bool:
		return &Schema{Type: "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return &Schema{Type: "integer"}
	case reflect.Float32, reflect.Float64:
		return &Schema{Type: "number"}
	case reflect.String:
		return &Schema{Type: "string"}
	case reflect.Interface:
		return &Schema{}
	case reflect.Slice, reflect.Array:
		return &Schema{
			Type:  "array",
			Items: reflectType(t.Elem(), seen),
		}
	case reflect.Map:
		schema := &Schema{Type: "object"}
		elem := t.Elem()
		for elem.Kind() == reflect.Pointer {
			elem = elem.Elem()
		}
		if elem.Kind() == reflect.Interface {
			schema.AdditionalProperties = true
		} else {
			schema.AdditionalProperties = reflectType(t.Elem(), seen)
		}
		return schema
	case reflect.Struct:
		return reflectStruct(t, seen)
	default:
		return &Schema{}
	}
}

func reflectStruct(t reflect.Type, seen map[reflect.Type]bool) *Schema {
	if seen[t] {
		return &Schema{Type: "object"}
	}
	seen[t] = true
	defer delete(seen, t)

	schema := &Schema{
		Type:                 "object",
		Properties:           make(map[string]*Schema),
		AdditionalProperties: false,
	}
	reqSet := make(map[string]bool)
	collectStructFields(t, schema, reqSet, seen)
	if len(schema.Properties) == 0 {
		schema.Properties = nil
	}
	return schema
}

func collectStructFields(t reflect.Type, target *Schema, reqSet map[string]bool, seen map[reflect.Type]bool) {
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		jsonTag := field.Tag.Get("json")
		if jsonTag == "-" {
			continue
		}
		name, opts := parseJSONTag(jsonTag)

		if field.Anonymous && name == "" {
			ft := field.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && ft != timeType {
				if !seen[ft] {
					seen[ft] = true
					collectStructFields(ft, target, reqSet, seen)
					delete(seen, ft)
				}
				continue
			}
		}

		if field.PkgPath != "" {
			continue
		}
		if name == "" {
			name = field.Name
		}

		prop := reflectType(field.Type, seen)
		required := !hasTagOption(opts, "omitempty") && !hasTagOption(opts, "omitzero")
		if tag := field.Tag.Get("jsonschema"); tag != "" {
			if forceReq := applySchemaTag(prop, tag); forceReq {
				required = true
			}
		}

		target.Properties[name] = prop
		if required && !reqSet[name] {
			reqSet[name] = true
			target.Required = append(target.Required, name)
		}
	}
}

func parseJSONTag(tag string) (string, []string) {
	if tag == "" {
		return "", nil
	}
	parts := strings.Split(tag, ",")
	return parts[0], parts[1:]
}

func hasTagOption(opts []string, target string) bool {
	for _, opt := range opts {
		if opt == target {
			return true
		}
	}
	return false
}

func applySchemaTag(schema *Schema, tag string) (forceRequired bool) {
	parts := strings.Split(tag, ",")
	for _, raw := range parts {
		part := strings.TrimSpace(raw)
		if part == "" {
			continue
		}
		if part == "required" {
			forceRequired = true
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		switch key {
		case "title":
			schema.Title = val
		case "description":
			schema.Description = val
		case "format":
			schema.Format = val
		case "pattern":
			schema.Pattern = val
		case "enum":
			schema.Enum = append(schema.Enum, coerceTagValue(val, schema.Type))
		case "default":
			schema.Default = coerceTagValue(val, schema.Type)
		case "minimum":
			if n, err := strconv.ParseFloat(val, 64); err == nil {
				schema.Minimum = &n
			}
		case "maximum":
			if n, err := strconv.ParseFloat(val, 64); err == nil {
				schema.Maximum = &n
			}
		case "minLength":
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				schema.MinLength = &n
			}
		case "maxLength":
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				schema.MaxLength = &n
			}
		case "minItems":
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				schema.MinItems = &n
			}
		case "maxItems":
			if n, err := strconv.ParseUint(val, 10, 64); err == nil {
				schema.MaxItems = &n
			}
		}
	}
	return forceRequired
}

func coerceTagValue(raw string, schemaType string) any {
	switch schemaType {
	case "integer":
		if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return n
		}
	case "number":
		if n, err := strconv.ParseFloat(raw, 64); err == nil {
			return n
		}
	case "boolean":
		if b, err := strconv.ParseBool(raw); err == nil {
			return b
		}
	}
	return raw
}
