package route

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/validate"
)

const defaultMaxBodyBytes int64 = 32 << 20 // 32 MiB

var errBodyTooLarge = errors.New("request body exceeds maximum allowed size")

type bodyReadCache struct {
	body   []byte
	loaded bool
}

// InputValidator is implemented by inputs that define validation rules.
type InputValidator interface {
	Validate(*validate.Validator)
}

// Input binds and validates request data into T.
func (ctx *Context) Input[T any]() (*T, error) {
	if ctx == nil {
		return nil, validate.Invalid(validate.FieldError{Code: "bind", Message: "context is nil"})
	}
	var input T
	if err := ctx.Bind(&input); err != nil {
		return nil, err
	}
	if err := ctx.Validate(&input); err != nil {
		return nil, err
	}
	return &input, nil
}

// Bind binds request data into a struct pointer.
func (ctx *Context) Bind(input any) error {
	value := reflect.ValueOf(input)
	if value.Kind() != reflect.Pointer || value.IsNil() {
		return validate.Invalid(validate.FieldError{Code: "bind", Message: "input must be a non-nil pointer"})
	}
	value = value.Elem()
	if value.Kind() != reflect.Struct {
		return validate.Invalid(validate.FieldError{Code: "bind", Message: "input must point to struct"})
	}
	return ctx.bindStruct(value)
}

// Validate runs input Validate(v) rules when implemented.
func (ctx *Context) Validate(input any) error {
	validator, ok := input.(InputValidator)
	if !ok {
		return nil
	}
	builder := validate.New(input, ctx)
	validator.Validate(builder)
	return builder.Run()
}

type fieldBindKind uint8

const (
	bindKindValue fieldBindKind = iota
	bindKindBody
	bindKindFile
)

type bindSource struct {
	source string
	name   string
}

type fieldBindSpec struct {
	index       []int
	name        string
	displayName string
	kind        fieldBindKind
	bodyMode    string
	fileTag     string
	sources     []bindSource
	defaultVal  string
}

type structBindPlan struct {
	hasJSON bool
	fields  []fieldBindSpec
}

var bindPlanCache sync.Map // map[reflect.Type]*structBindPlan

func getStructBindPlan(t reflect.Type) *structBindPlan {
	if cached, ok := bindPlanCache.Load(t); ok {
		return cached.(*structBindPlan)
	}
	plan := buildStructBindPlan(t)
	actual, _ := bindPlanCache.LoadOrStore(t, plan)
	return actual.(*structBindPlan)
}

func buildStructBindPlan(t reflect.Type) *structBindPlan {
	plan := &structBindPlan{
		hasJSON: hasJSONFields(t),
	}
	collectBindSpecs(t, nil, &plan.fields)
	return plan
}

func collectBindSpecs(t reflect.Type, prefix []int, out *[]fieldBindSpec) {
	for i := 0; i < t.NumField(); i++ {
		ft := t.Field(i)
		idx := make([]int, len(prefix)+1)
		copy(idx, prefix)
		idx[len(prefix)] = i

		if ft.Anonymous && ft.Type.Kind() == reflect.Struct && !hasBindingTag(ft) {
			collectBindSpecs(ft.Type, idx, out)
			continue
		}
		if ft.PkgPath != "" {
			continue
		}
		if isBodyField(ft) {
			mode := ft.Tag.Get("body")
			if mode == "" {
				mode = "json"
			}
			*out = append(*out, fieldBindSpec{
				index:       idx,
				name:        ft.Name,
				displayName: fieldName(ft),
				kind:        bindKindBody,
				bodyMode:    mode,
			})
			continue
		}
		if isFileField(ft) {
			*out = append(*out, fieldBindSpec{
				index:       idx,
				name:        ft.Name,
				displayName: fieldName(ft),
				kind:        bindKindFile,
				fileTag:     ft.Tag.Get("file"),
			})
			continue
		}
		if ft.Type.Kind() == reflect.Struct && !hasBindingTag(ft) {
			collectBindSpecs(ft.Type, idx, out)
			continue
		}
		sources := parseBindSources(ft.Tag)
		defaultVal := ft.Tag.Get("default")
		if len(sources) == 0 && defaultVal == "" {
			continue
		}
		*out = append(*out, fieldBindSpec{
			index:       idx,
			name:        ft.Name,
			displayName: fieldName(ft),
			kind:        bindKindValue,
			sources:     sources,
			defaultVal:  defaultVal,
		})
	}
}

func parseBindSources(tag reflect.StructTag) []bindSource {
	var sources []bindSource
	for _, key := range []string{"path", "param", "query", "header", "cookie", "form"} {
		if name := tag.Get(key); name != "" && name != "-" {
			sources = append(sources, bindSource{source: key, name: name})
		}
	}
	if bindTag := tag.Get("bind"); bindTag != "" {
		for _, part := range strings.Split(bindTag, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			source, name, ok := strings.Cut(part, ":")
			if !ok || name == "" || name == "-" {
				continue
			}
			sources = append(sources, bindSource{source: source, name: name})
		}
	}
	return sources
}

func fieldByIndex(value reflect.Value, index []int) reflect.Value {
	if len(index) == 1 {
		return value.Field(index[0])
	}
	return value.FieldByIndex(index)
}

func (ctx *Context) bindStruct(value reflect.Value) error {
	plan := getStructBindPlan(value.Type())
	var cache bodyReadCache
	if plan.hasJSON {
		if err := ctx.bindJSONBody(value, &cache); err != nil {
			return err
		}
	}
	for i := range plan.fields {
		spec := &plan.fields[i]
		field := fieldByIndex(value, spec.index)
		if !field.CanSet() {
			continue
		}
		switch spec.kind {
		case bindKindBody:
			if err := ctx.bindBodyFieldPlan(field, spec, &cache); err != nil {
				return err
			}
		case bindKindFile:
			if err := ctx.bindFileFieldPlan(field, spec); err != nil {
				return err
			}
		case bindKindValue:
			raw, ok := ctx.bindingValueFromSources(spec.sources)
			if !ok && spec.defaultVal != "" {
				raw = spec.defaultVal
				ok = true
			}
			if !ok {
				continue
			}
			if err := setField(field, raw); err != nil {
				return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "cast", Message: fmt.Sprintf("%s type conversion failed", spec.displayName)})
			}
		}
	}
	return nil
}

func (ctx *Context) bindingValueFromSources(sources []bindSource) (string, bool) {
	for i := range sources {
		if value, ok := ctx.valueFromTag(sources[i].source, sources[i].name); ok {
			return value, true
		}
	}
	return "", false
}

func (ctx *Context) valueFromTag(source string, name string) (string, bool) {
	if name == "" || name == "-" {
		return "", false
	}
	switch source {
	case "path", "param":
		value, ok := ctx.params[name]
		return value, ok && value != ""
	case "query":
		if ctx.request == nil {
			return "", false
		}
		values, ok := ctx.cachedQuery()[name]
		if !ok || len(values) == 0 {
			return "", false
		}
		if len(values) == 1 {
			return values[0], true
		}
		return strings.Join(values, ","), true
	case "header":
		if ctx.request == nil {
			return "", false
		}
		value := ctx.request.Header.Get(name)
		return value, value != ""
	case "cookie":
		if ctx.request == nil {
			return "", false
		}
		cookie, err := ctx.request.Cookie(name)
		if err != nil {
			return "", false
		}
		return cookie.Value, true
	case "form":
		if ctx.request == nil {
			return "", false
		}
		if err := ctx.request.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
			return "", false
		}
		value := ctx.request.FormValue(name)
		return value, value != ""
	default:
		return "", false
	}
}

func (ctx *Context) readBoundedBody(cache *bodyReadCache) ([]byte, error) {
	if cache != nil && cache.loaded {
		return cache.body, nil
	}
	if ctx.request == nil || ctx.request.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(ctx.request.Body, defaultMaxBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > defaultMaxBodyBytes {
		return nil, errBodyTooLarge
	}
	ctx.request.Body = io.NopCloser(bytes.NewReader(body))
	if cache != nil {
		cache.body = body
		cache.loaded = true
	}
	return body, nil
}

func (ctx *Context) bindJSONBody(value reflect.Value, cache *bodyReadCache) error {
	if ctx.request == nil || ctx.request.Body == nil || !strings.Contains(ctx.request.Header.Get("Content-Type"), "application/json") {
		return nil
	}
	body, err := ctx.readBoundedBody(cache)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			return validate.Invalid(validate.FieldError{Code: "body_too_large", Message: errBodyTooLarge.Error()})
		}
		return validate.Invalid(validate.FieldError{Code: "body", Message: "failed to read request body"})
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	target := value.Addr().Interface()
	if err := json.Unmarshal(body, target); err != nil {
		return validate.Invalid(validate.FieldError{Code: "json", Message: "invalid JSON format"})
	}
	return nil
}

func hasJSONFields(valueType reflect.Type) bool {
	return hasJSONFieldsVisited(valueType, nil)
}

func hasJSONFieldsVisited(valueType reflect.Type, visited map[reflect.Type]bool) bool {
	for valueType.Kind() == reflect.Pointer {
		valueType = valueType.Elem()
	}
	if valueType.Kind() != reflect.Struct {
		return false
	}
	if visited == nil {
		visited = make(map[reflect.Type]bool)
	}
	if visited[valueType] {
		return false
	}
	visited[valueType] = true
	for i := 0; i < valueType.NumField(); i++ {
		field := valueType.Field(i)
		if field.Anonymous {
			ft := field.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct && !hasBindingTag(field) {
				if hasJSONFieldsVisited(ft, visited) {
					return true
				}
				continue
			}
		}
		if field.PkgPath != "" {
			continue
		}
		if tag := field.Tag.Get("json"); tag != "" && tag != "-" && !isBodyField(field) {
			return true
		}
	}
	return false
}

func isBodyField(field reflect.StructField) bool {
	return field.Tag.Get("body") != "" || field.Name == "Body"
}

func (ctx *Context) bindBodyFieldPlan(field reflect.Value, spec *fieldBindSpec, cache *bodyReadCache) error {
	if ctx.request == nil || ctx.request.Body == nil {
		return nil
	}
	mode := spec.bodyMode
	if mode == "stream" {
		return setStreamField(field, ctx.request)
	}
	body, err := ctx.readBoundedBody(cache)
	if err != nil {
		if errors.Is(err, errBodyTooLarge) {
			return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "body_too_large", Message: errBodyTooLarge.Error()})
		}
		return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "body", Message: "failed to read request body"})
	}
	switch mode {
	case "json":
		if field.Type() == reflect.TypeOf(core.JSONRaw{}) {
			field.Set(reflect.ValueOf(core.JSONRaw(body)))
			return nil
		}
		if len(bytes.TrimSpace(body)) == 0 {
			return nil
		}
		if err := json.Unmarshal(body, field.Addr().Interface()); err != nil {
			return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "json", Message: "invalid JSON format"})
		}
	case "bytes":
		if field.Kind() == reflect.Slice && field.Type().Elem().Kind() == reflect.Uint8 {
			field.Set(reflect.ValueOf(body).Convert(field.Type()))
			return nil
		}
		return setField(field, string(body))
	case "string":
		return setField(field, string(body))
	default:
		return setField(field, string(body))
	}
	return nil
}

func setStreamField(field reflect.Value, request *http.Request) error {
	stream := core.Stream{Reader: request.Body, Size: request.ContentLength, ContentType: request.Header.Get("Content-Type")}
	if field.Type() == reflect.TypeOf(core.Stream{}) {
		field.Set(reflect.ValueOf(stream))
		return nil
	}
	if field.Kind() == reflect.Pointer && field.Type().Elem() == reflect.TypeOf(core.Stream{}) {
		field.Set(reflect.ValueOf(&stream))
		return nil
	}
	return nil
}

func isFileField(field reflect.StructField) bool {
	return field.Tag.Get("file") != ""
}

func (ctx *Context) bindFileFieldPlan(field reflect.Value, spec *fieldBindSpec) error {
	if ctx.request == nil {
		return nil
	}
	if err := ctx.request.ParseMultipartForm(32 << 20); err != nil && err != http.ErrNotMultipart {
		return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "file", Message: "failed to parse uploaded file"})
	}
	name := spec.fileTag
	if name == "" || name == "-" || ctx.request.MultipartForm == nil || ctx.request.MultipartForm.File == nil {
		return nil
	}
	files := ctx.request.MultipartForm.File[name]
	if len(files) == 0 {
		return nil
	}
	if field.Kind() == reflect.Slice {
		items := reflect.MakeSlice(field.Type(), 0, len(files))
		for _, header := range files {
			item, ok := uploadFileValue(header, field.Type().Elem())
			if !ok {
				return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "file", Message: "invalid file field type"})
			}
			items = reflect.Append(items, item)
		}
		field.Set(items)
		return nil
	}
	item, ok := uploadFileValue(files[0], field.Type())
	if !ok {
		return validate.Invalid(validate.FieldError{Field: spec.name, Name: spec.displayName, Code: "file", Message: "invalid file field type"})
	}
	field.Set(item)
	return nil
}

func uploadFileValue(header *multipart.FileHeader, target reflect.Type) (reflect.Value, bool) {
	contentType := ""
	if header.Header != nil {
		contentType = header.Header.Get("Content-Type")
	}
	file := core.UploadFile{Filename: header.Filename, Size: header.Size, ContentType: contentType, Header: header}
	value := reflect.ValueOf(file)
	if value.Type().AssignableTo(target) {
		return value, true
	}
	if target.Kind() == reflect.Pointer && value.Type().AssignableTo(target.Elem()) {
		pointer := reflect.New(target.Elem())
		pointer.Elem().Set(value)
		return pointer, true
	}
	return reflect.Value{}, false
}

func hasBindingTag(field reflect.StructField) bool {
	for _, tag := range []string{"path", "param", "query", "header", "cookie", "form", "bind", "body", "file"} {
		if field.Tag.Get(tag) != "" {
			return true
		}
	}
	return false
}

func fieldName(field reflect.StructField) string {
	for _, tag := range []string{"label", "json", "query", "path", "param", "header", "cookie", "form", "file"} {
		value := field.Tag.Get(tag)
		if value != "" && value != "-" {
			return strings.Split(value, ",")[0]
		}
	}
	return field.Name
}

func setField(field reflect.Value, raw string) error {
	if field.Kind() == reflect.Pointer {
		converted, ok := convertValue(raw, field.Type())
		if !ok {
			return fmt.Errorf("cast failed")
		}
		field.Set(converted)
		return nil
	}
	if field.Kind() == reflect.Slice && field.Type().Elem().Kind() != reflect.Uint8 {
		parts := splitValues(raw)
		slice := reflect.MakeSlice(field.Type(), 0, len(parts))
		for _, part := range parts {
			item := reflect.New(field.Type().Elem()).Elem()
			if err := setField(item, part); err != nil {
				return err
			}
			slice = reflect.Append(slice, item)
		}
		field.Set(slice)
		return nil
	}
	converted, ok := convertValue(raw, field.Type())
	if !ok {
		return fmt.Errorf("cast failed")
	}
	field.Set(converted)
	return nil
}

func splitValues(raw string) []string {
	parts := strings.Split(raw, ",")
	items := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			items = append(items, part)
		}
	}
	return items
}

func convertValue(raw string, target reflect.Type) (reflect.Value, bool) {
	if target.Kind() == reflect.Pointer {
		converted, ok := convertValue(raw, target.Elem())
		if !ok {
			return reflect.Value{}, false
		}
		pointer := reflect.New(target.Elem())
		pointer.Elem().Set(converted)
		return pointer, true
	}
	if target.Kind() == reflect.Slice && target.Elem().Kind() == reflect.Uint8 {
		return reflect.ValueOf([]byte(raw)).Convert(target), true
	}
	if target == reflect.TypeOf(time.Duration(0)) {
		value, ok := core.CastOK[time.Duration](raw)
		return reflect.ValueOf(value), ok
	}
	if target == reflect.TypeOf(time.Time{}) {
		value, ok := core.CastOK[time.Time](raw)
		return reflect.ValueOf(value), ok
	}
	switch target.Kind() {
	case reflect.String:
		return reflect.ValueOf(core.Cast[string](raw)).Convert(target), true
	case reflect.Bool:
		value, ok := core.CastOK[bool](raw)
		return reflect.ValueOf(value).Convert(target), ok
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value, ok := core.CastOK[int64](raw)
		if !ok || target.OverflowInt(value) {
			return reflect.Value{}, false
		}
		result := reflect.New(target).Elem()
		result.SetInt(value)
		return result, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		value, ok := core.CastOK[uint64](raw)
		if !ok || target.OverflowUint(value) {
			return reflect.Value{}, false
		}
		result := reflect.New(target).Elem()
		result.SetUint(value)
		return result, true
	case reflect.Float32, reflect.Float64:
		value, ok := core.CastOK[float64](raw)
		if !ok || target.OverflowFloat(value) {
			return reflect.Value{}, false
		}
		result := reflect.New(target).Elem()
		result.SetFloat(value)
		return result, true
	default:
		return reflect.Value{}, false
	}
}
