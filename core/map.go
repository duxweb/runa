package core

import (
	"maps"
	"reflect"
)

// CloneMap copies a Runa map.
func CloneMap(input Map) Map {
	return cloneMap(input)
}

// CloneStringMap deep-copies a map[string]any with nested maps and slices.
func CloneStringMap(input map[string]any) map[string]any {
	return cloneMap(input)
}

func cloneMap[M ~map[string]any](input M) M {
	if input == nil {
		return nil
	}
	out := make(M, len(input))
	for key, value := range input {
		out[key] = cloneAny(value)
	}
	return out
}

func cloneMaps[M ~map[string]any](input []M) []M {
	if input == nil {
		return nil
	}
	out := make([]M, len(input))
	for i, item := range input {
		out[i] = cloneMap(item)
	}
	return out
}

func cloneAny(value any) any {
	switch typed := value.(type) {
	case nil, string, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return typed
	case Map:
		return CloneMap(typed)
	case map[string]any:
		return CloneStringMap(typed)
	case map[string]string:
		return maps.Clone(typed)
	case []map[string]any:
		return cloneMaps(typed)
	case []Map:
		return cloneMaps(typed)
	case []any:
		if typed == nil {
			return typed
		}
		items := make([]any, len(typed))
		for i, item := range typed {
			items[i] = cloneAny(item)
		}
		return items
	case []string:
		return append([]string(nil), typed...)
	case []byte:
		return append([]byte(nil), typed...)
	default:
		reflected := reflect.ValueOf(value)
		if !reflected.IsValid() {
			return value
		}
		if reflected.Kind() == reflect.Slice && !reflected.IsNil() {
			out := reflect.MakeSlice(reflected.Type(), reflected.Len(), reflected.Len())
			reflect.Copy(out, reflected)
			return out.Interface()
		}
		return value
	}
}
