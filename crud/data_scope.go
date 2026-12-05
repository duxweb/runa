package crud

import (
	"net/http"
	"reflect"

	"github.com/duxweb/runa/route"
)

// DataScope registers one data scope for the builder. The query callback runs after
// the business query callbacks; both callbacks can use c.Action to select a policy.
// checkWrite receives the original model (nil for create) and sees the final c.Model
// before persistence. A nil checkWrite denies create, edit, and non-empty PATCH.
func (b *Builder[Model, Query]) DataScope(query QueryFunc[Model, Query], checkWrite func(*Context[Model], *Model) error) *Builder[Model, Query] {
	if b.scopeQuery != nil {
		panic("crud data scope is already registered")
	}
	if query == nil {
		panic("crud data scope query is required")
	}
	b.scopeQuery = query
	b.checkWrite = checkWrite
	return b
}

func (b *Builder[Model, Query]) checkDataScopeWrite(c *Context[Model], original *Model) error {
	if !c.HasDataScope() {
		return nil
	}
	if b.checkWrite == nil {
		return c.Error(http.StatusForbidden, "data scope write check is required")
	}
	return b.checkWrite(c, original)
}

func scopedWriteResult[Model any](c *Context[Model], model *Model, err error) error {
	if err == nil && c.HasDataScope() && model == nil {
		return c.Error(http.StatusNotFound, "not found")
	}
	return err
}

func unsupportedDataScopeAction(action string) error {
	return &route.HTTPError{Status: http.StatusForbidden, Message: action + " is not supported with data scope"}
}

func (b *Builder[Model, Query]) snapshotWriteModel(model *Model) *Model {
	if b.checkWrite == nil {
		return nil
	}
	return snapshotValue(reflect.ValueOf(model), make(map[modelReference]reflect.Value)).Interface().(*Model)
}

type modelReference struct {
	typ     reflect.Type
	pointer uintptr
	length  int
}

func snapshotValue(value reflect.Value, seen map[modelReference]reflect.Value) reflect.Value {
	switch value.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if value.IsNil() {
			return value
		}
		ref := modelReference{typ: value.Type(), pointer: value.Pointer()}
		if value.Kind() == reflect.Slice {
			ref.length = value.Len()
		}
		if copy, ok := seen[ref]; ok {
			return copy
		}
		switch value.Kind() {
		case reflect.Pointer:
			copy := reflect.New(value.Type().Elem()).Convert(value.Type())
			seen[ref] = copy
			copy.Elem().Set(snapshotValue(value.Elem(), seen))
			return copy
		case reflect.Map:
			copy := reflect.MakeMapWithSize(value.Type(), value.Len())
			seen[ref] = copy
			for items := value.MapRange(); items.Next(); {
				copy.SetMapIndex(snapshotValue(items.Key(), seen), snapshotValue(items.Value(), seen))
			}
			return copy
		case reflect.Slice:
			copy := reflect.MakeSlice(value.Type(), value.Len(), value.Len())
			seen[ref] = copy
			for i := range value.Len() {
				copy.Index(i).Set(snapshotValue(value.Index(i), seen))
			}
			return copy
		}
	case reflect.Interface:
		if !value.IsNil() {
			copy := reflect.New(value.Type()).Elem()
			copy.Set(snapshotValue(value.Elem(), seen))
			return copy
		}
	case reflect.Struct:
		copy := reflect.New(value.Type()).Elem()
		copy.Set(value)
		for i := range value.NumField() {
			if copy.Field(i).CanSet() {
				copy.Field(i).Set(snapshotValue(value.Field(i), seen))
			}
		}
		return copy
	case reflect.Array:
		copy := reflect.New(value.Type()).Elem()
		for i := range value.Len() {
			copy.Index(i).Set(snapshotValue(value.Index(i), seen))
		}
		return copy
	}
	return value
}
