package filter

import (
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/duxweb/runa/core"
)

var timeType = reflect.TypeOf(time.Time{})

// Operator describes a filter operation.
type Operator string

const (
	EqOp      Operator = "eq"
	LikeOp    Operator = "like"
	InOp      Operator = "in"
	BetweenOp Operator = "between"
	SearchOp  Operator = "search"
	SwitchOp  Operator = "switch"
)

// Filter describes one request filter mapping.
type Filter struct {
	Name     string
	Target   string
	Operator Operator
	Type     reflect.Type
	Meta     core.Map
}

// Field sets the target store field.
func (filter Filter) Field(name string) Filter {
	filter.Target = name
	return filter
}

// MetaValue sets filter metadata.
func (filter Filter) MetaValue(key string, value any) Filter {
	if filter.Meta == nil {
		filter.Meta = make(core.Map)
	}
	filter.Meta[key] = value
	return filter
}

// Value stores a parsed filter value for the current request.
type Value struct {
	Name     string
	Target   string
	Operator Operator
	Value    any
	Meta     core.Map
}

// Eq creates an equality filter.
func Eq[T any](name string) Filter {
	return Filter{Name: name, Target: name, Operator: EqOp, Type: core.TypeOf[T]()}
}

// Like creates a like filter.
func Like(name string) Filter {
	return Filter{Name: name, Target: name, Operator: LikeOp}
}

// In creates an in filter.
func In[T any](name string) Filter {
	return Filter{Name: name, Target: name, Operator: InOp, Type: core.TypeOf[T]()}
}

// Between creates a between filter.
func Between[T any](name string) Filter {
	return Filter{Name: name, Target: name, Operator: BetweenOp, Type: core.TypeOf[T]()}
}

// Search creates a full-text search filter.
func Search(name string, fields ...string) Filter {
	return Filter{Name: name, Target: name, Operator: SearchOp, Meta: core.Map{"fields": fields}}
}

// Switch creates a mapped value filter.
func Switch[T comparable](name string, values map[T]T) Filter {
	return Filter{Name: name, Target: name, Operator: SwitchOp, Type: core.TypeOf[T](), Meta: core.Map{"values": values}}
}

// Parse converts a raw request value into a filter value.
func (filter Filter) Parse(raw string) Value {
	parsed, ok := filter.ParseOK(raw)
	if !ok {
		return Value{Name: filter.Name, Target: filter.Target, Operator: filter.Operator, Value: nil, Meta: filter.Meta}
	}
	return parsed
}

// ParseOK converts a raw request value into a filter value and reports whether parsing succeeded.
func (filter Filter) ParseOK(raw string) (Value, bool) {
	var value any
	switch filter.Operator {
	case InOp:
		parts := strings.Split(raw, ",")
		values := make([]any, 0, len(parts))
		for _, part := range parts {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			casted, ok := filter.cast(trimmed)
			if !ok {
				continue
			}
			values = append(values, casted)
		}
		if len(values) == 0 {
			return Value{}, false
		}
		value = values
	case BetweenOp:
		parts := strings.Split(raw, ",")
		values := make([]any, 0, len(parts))
		for _, part := range parts {
			trimmed := strings.TrimSpace(part)
			if trimmed == "" {
				continue
			}
			casted, ok := filter.cast(trimmed)
			if !ok {
				return Value{}, false
			}
			values = append(values, casted)
		}
		if len(values) < 2 {
			return Value{}, false
		}
		value = values
	case SwitchOp:
		casted, ok := filter.cast(strings.TrimSpace(raw))
		if !ok {
			return Value{}, false
		}
		mapped, ok := switchValue(filter.Meta["values"], casted)
		if !ok {
			return Value{}, false
		}
		value = mapped
	default:
		casted, ok := filter.cast(raw)
		if !ok {
			return Value{}, false
		}
		value = casted
	}
	return Value{Name: filter.Name, Target: filter.Target, Operator: filter.Operator, Value: value, Meta: filter.Meta}, true
}

func (filter Filter) cast(value string) (any, bool) {
	if filter.Type == nil {
		return value, true
	}
	target := filter.Type
	for target.Kind() == reflect.Pointer {
		target = target.Elem()
	}
	if target == timeType {
		return parseFilterTime(value)
	}
	switch target.Kind() {
	case reflect.String:
		return value, true
	case reflect.Int:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, strconv.IntSize)
		if err != nil {
			return nil, false
		}
		return int(parsed), true
	case reflect.Int8:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 8)
		if err != nil {
			return nil, false
		}
		return int8(parsed), true
	case reflect.Int16:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 16)
		if err != nil {
			return nil, false
		}
		return int16(parsed), true
	case reflect.Int32:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 32)
		if err != nil {
			return nil, false
		}
		return int32(parsed), true
	case reflect.Int64:
		parsed, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return nil, false
		}
		return parsed, true
	case reflect.Uint:
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, strconv.IntSize)
		if err != nil {
			return nil, false
		}
		return uint(parsed), true
	case reflect.Uint8:
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 8)
		if err != nil {
			return nil, false
		}
		return uint8(parsed), true
	case reflect.Uint16:
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 16)
		if err != nil {
			return nil, false
		}
		return uint16(parsed), true
	case reflect.Uint32:
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 32)
		if err != nil {
			return nil, false
		}
		return uint32(parsed), true
	case reflect.Uint64:
		parsed, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			return nil, false
		}
		return parsed, true
	case reflect.Float32:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 32)
		if err != nil {
			return nil, false
		}
		return float32(parsed), true
	case reflect.Float64:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return nil, false
		}
		return parsed, true
	case reflect.Bool:
		parsed, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return nil, false
		}
		return parsed, true
	default:
		return value, true
	}
}

func parseFilterTime(value string) (time.Time, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, trimmed); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

func switchValue(values any, key any) (any, bool) {
	reflected := reflect.ValueOf(values)
	if reflected.Kind() != reflect.Map {
		return nil, false
	}
	keyValue := reflect.ValueOf(key)
	if !keyValue.IsValid() {
		return nil, false
	}
	if !keyValue.Type().AssignableTo(reflected.Type().Key()) {
		if keyValue.Type().ConvertibleTo(reflected.Type().Key()) {
			keyValue = keyValue.Convert(reflected.Type().Key())
		} else {
			return nil, false
		}
	}
	value := reflected.MapIndex(keyValue)
	if !value.IsValid() {
		return nil, false
	}
	return value.Interface(), true
}
