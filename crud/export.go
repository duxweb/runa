package crud

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/route"
	"github.com/duxweb/runa/storage"
)

// Exporter configures export behavior.
type Exporter[Model any, Output any] struct {
	config exportConfig[Model, Output]
}

// Name sets exported file base name.
func (exporter *Exporter[Model, Output]) Name(value string) *Exporter[Model, Output] {
	exporter.config.name = value
	return exporter
}

// Formats sets allowed export formats.
func (exporter *Exporter[Model, Output]) Formats(values ...string) *Exporter[Model, Output] {
	exporter.config.formats = append([]string(nil), values...)
	return exporter
}

// Batch sets export batch size.
func (exporter *Exporter[Model, Output]) Batch(size int) *Exporter[Model, Output] {
	exporter.config.batch = size
	return exporter
}

// Queue configures async export callbacks.
func (exporter *Exporter[Model, Output]) Queue(name string, configure func(*ExportQueue[Model, Output]) error) *Exporter[Model, Output] {
	queue := &ExportQueue[Model, Output]{name: name}
	if configure != nil {
		_ = configure(queue)
	}
	exporter.config.queue = queue
	return exporter
}

// Dispatch sets the queue dispatcher used by async export.
func (exporter *Exporter[Model, Output]) Dispatch(dispatcher ExportDispatch) *Exporter[Model, Output] {
	exporter.config.dispatch = dispatcher
	return exporter
}

// DiskResolver sets the storage disk resolver used by async export workers.
func (exporter *Exporter[Model, Output]) DiskResolver(fn func(*Context[Model], string) (ExportDisk, error)) *Exporter[Model, Output] {
	exporter.config.diskFunc = fn
	return exporter
}

// Disk sets async export disk name.
func (exporter *Exporter[Model, Output]) Disk(name string) *Exporter[Model, Output] {
	exporter.config.disk = name
	return exporter
}

// Path sets async export path prefix.
func (exporter *Exporter[Model, Output]) Path(path string) *Exporter[Model, Output] {
	exporter.config.path = path
	return exporter
}

// Field adds one exported field.
func (exporter *Exporter[Model, Output]) Field(name string) *ExportField[Model, Output] {
	field := &ExportField[Model, Output]{name: name, title: name}
	exporter.config.fields = append(exporter.config.fields, field)
	return field
}

func (exporter *Exporter[Model, Output]) runExport[Query any](builder *Builder[Model, Query], c *Context[Model]) error {
	if exporter.config.queue != nil {
		if builder.scopeQuery != nil {
			return unsupportedDataScopeAction("async export")
		}
		request := &ExportRequest{
			RouteID: c.Route().RouteName,
			Format:  exporter.format(c),
			Query:   queryMap(c),
			Lang:    c.Lang(),
			Meta:    make(core.Map),
		}
		if info, ok := c.Locals("runa.auth").(interface{ AuthData() core.Map }); ok {
			request.Auth = info.AuthData()
		} else if info, ok := c.Locals("runa.auth").(interface{ DataMap() core.Map }); ok {
			request.Auth = info.DataMap()
		}
		if exporter.config.queue.start != nil {
			result, err := exporter.config.queue.start(c, request)
			if err != nil {
				return err
			}
			if result != nil && request.ID == "" {
				request.ID = result.ID
			}
			if err := exporter.dispatch(c.Context.Context(), c.Route().RouteName, request); err != nil {
				return err
			}
			if result != nil && result.ID == "" {
				result.ID = request.ID
			}
			return c.JSON(result)
		}
		if err := exporter.dispatch(c.Context.Context(), c.Route().RouteName, request); err != nil {
			return err
		}
		result := &ExportResult{ID: request.ID, Status: "pending"}
		return c.JSON(result)
	}
	format := exporter.format(c)
	return exporter.writeBatches(builder, c, format, false, func(contentType string) io.Writer {
		name := exporter.config.name
		if name == "" {
			name = "export"
		}
		w := c.Response()
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.`+format+`"`)
		w.Header().Set("Content-Type", contentType)
		return w
	})
}

// writeBatches transforms each batch before requesting the next. Custom
// encoders retain their whole-table contract, but never retain all models.
func (exporter *Exporter[Model, Output]) writeBatches[Query any](builder *Builder[Model, Query], c *Context[Model], format string, async bool, output func(string) io.Writer) error {
	encoder, ok := exportEncoder(format)
	if !ok || !formatAllowed(exporter.config.formats, format) {
		return unsupportedExportFormat(format)
	}
	query, err := builder.queryFor(c, true)
	if err != nil {
		return err
	}
	batches := func(visit func(ExportTable) error) error {
		emitted := false
		emit := func(items []*Model) error {
			table, err := exporter.table(c, items)
			if err != nil {
				return err
			}
			emitted = true
			return visit(table)
		}
		if store, ok := builder.store.(ExportStore[Model, Query]); ok {
			batch := exporter.config.batch
			if batch <= 0 {
				batch = 500
			}
			if err := store.Export(c, query, batch, emit); err != nil {
				return err
			}
		} else {
			if async {
				return fmt.Errorf("async export requires ExportStore")
			}
			items, _, err := builder.store.List(c, query)
			if err != nil {
				return err
			}
			if err := emit(items); err != nil {
				return err
			}
		}
		if !emitted {
			return emit(nil)
		}
		return nil
	}
	if encoder.stream != nil {
		return encoder.stream(output(encoder.contentType), batches)
	}
	var full ExportTable
	if err := batches(func(table ExportTable) error {
		full.Headers = table.Headers
		full.Rows = append(full.Rows, table.Rows...)
		return nil
	}); err != nil {
		return err
	}
	data, contentType, err := encoder.legacy(full)
	if err != nil {
		return err
	}
	_, err = output(contentType).Write(data)
	return err
}

func (exporter *Exporter[Model, Output]) table(c *Context[Model], models []*Model) (ExportTable, error) {
	fields := exporter.fields()
	headers := make([]string, 0, len(fields))
	for _, field := range fields {
		headers = append(headers, field.title)
	}
	colIndices, isStruct := resolveExportFieldIndices[Model, Output](fields)
	rows := make([][]any, 0, len(models))
	for _, model := range models {
		output, err := exporter.config.fn(c, model)
		if err != nil {
			return ExportTable{}, err
		}
		row := make([]any, 0, len(fields))
		var structVal reflect.Value
		structReady := false
		if isStruct {
			rv := reflect.ValueOf(output)
			for rv.Kind() == reflect.Pointer {
				if rv.IsNil() {
					rv = reflect.Value{}
					break
				}
				rv = rv.Elem()
			}
			if rv.IsValid() && rv.Kind() == reflect.Struct {
				structVal = rv
				structReady = true
			}
		}
		for i, field := range fields {
			if field.set != nil {
				value, err := field.set(c, output)
				if err != nil {
					return ExportTable{}, err
				}
				row = append(row, value)
				continue
			}
			if isStruct {
				if !structReady || len(colIndices[i]) == 0 {
					row = append(row, nil)
				} else {
					row = append(row, structVal.FieldByIndex(colIndices[i]).Interface())
				}
				continue
			}
			row = append(row, fieldValue(output, field.name))
		}
		rows = append(rows, row)
	}
	return ExportTable{Headers: headers, Rows: rows}, nil
}

func resolveExportFieldIndices[Model any, Output any](fields []*ExportField[Model, Output]) ([][]int, bool) {
	valueType := reflect.TypeFor[Output]()
	for valueType != nil && valueType.Kind() == reflect.Pointer {
		valueType = valueType.Elem()
	}
	if valueType == nil || valueType.Kind() != reflect.Struct {
		return nil, false
	}
	byName := make(map[string][]int, valueType.NumField()*2)
	for i := 0; i < valueType.NumField(); i++ {
		f := valueType.Field(i)
		if f.PkgPath != "" {
			continue
		}
		if _, exists := byName[f.Name]; !exists {
			byName[f.Name] = f.Index
		}
		if jn := jsonName(f); jn != "" {
			if _, exists := byName[jn]; !exists {
				byName[jn] = f.Index
			}
		}
	}
	indices := make([][]int, len(fields))
	for i, field := range fields {
		if field.set == nil {
			indices[i] = byName[field.name]
		}
	}
	return indices, true
}

func SafeExportValue(value any) any {
	switch typed := value.(type) {
	case string:
		return SafeExportText(typed)
	case fmt.Stringer:
		return SafeExportText(typed.String())
	default:
		return value
	}
}

func SafeExportText(value any) string {
	text := fmt.Sprint(value)
	if text == "" {
		return text
	}
	switch text[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + text
	default:
		return text
	}
}

func (exporter *Exporter[Model, Output]) fields() []*ExportField[Model, Output] {
	fields := exporter.config.fields
	if len(fields) == 0 {
		fields = defaultExportFields[Model, Output]()
	}
	return fields
}

func (exporter *Exporter[Model, Output]) format(c *Context[Model]) string {
	format := strings.ToLower(c.Query[string]("format"))
	if format != "" {
		return format
	}
	if len(exporter.config.formats) > 0 {
		return exporter.config.formats[0]
	}
	return "csv"
}

func (exporter *Exporter[Model, Output]) dispatch(ctx context.Context, routeID string, request *ExportRequest) error {
	if exporter.config.dispatch == nil {
		return fmt.Errorf("crud export queue %s dispatcher is not configured", exporter.config.queue.name)
	}
	if request.ID == "" {
		request.ID = fmt.Sprintf("export-%d", core.Now().UnixNano())
	}
	job := exporter.config.queue.job
	if job == "" {
		job = routeID + ".export"
	}
	_, err := exporter.config.dispatch(ctx, exporter.config.queue.name, job, *request)
	return err
}

// Run executes an async export request in a worker.
func (exporter *Exporter[Model, Output]) Run[Query any](ctx context.Context, builder *Builder[Model, Query], request ExportRequest) (file *ExportFile, err error) {
	if builder.scopeQuery != nil {
		return nil, unsupportedDataScopeAction("async export")
	}
	if request.Format == "" {
		request.Format = "csv"
	}
	if !formatAllowed(exporter.config.formats, request.Format) {
		return nil, unsupportedExportFormat(request.Format)
	}
	if request.Meta == nil {
		request.Meta = make(core.Map)
	}
	c := newContext[Model](route.NewContext(noopResponseWriter{}, exportHTTPRequest(ctx, request), nil, nil), ExportAction, builder.options)
	if exporter.config.queue != nil && exporter.config.queue.failed != nil {
		defer func() {
			if err != nil {
				_ = exporter.config.queue.failed(ctx, &request, err)
			}
		}()
	}
	diskName := exporter.config.disk
	if diskName == "" {
		diskName = storage.DiskLocal
	}
	if exporter.config.diskFunc == nil {
		return nil, fmt.Errorf("crud export disk resolver is not configured")
	}
	disk, err := exporter.config.diskFunc(c, diskName)
	if err != nil {
		return nil, err
	}
	path := exporter.filePath(&request)
	// Spool to a private temporary file so failed batches cannot publish
	// partial exports and storage drivers can rewind for retries.
	tmp, err := os.CreateTemp("", "runa-export-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	var mime string
	if err := exporter.writeBatches(builder, c, request.Format, true, func(contentType string) io.Writer {
		mime = contentType
		return tmp
	}); err != nil {
		return nil, err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if err := disk.Put(ctx, path, tmp, storage.ContentType(mime)); err != nil {
		return nil, err
	}
	url, _ := disk.URL(ctx, path)
	file = &ExportFile{Disk: diskName, Path: path, URL: url, Size: size}
	if exporter.config.queue != nil && exporter.config.queue.done != nil {
		if err := exporter.config.queue.done(ctx, &request, file); err != nil {
			return nil, err
		}
	}
	return file, nil
}

func (exporter *Exporter[Model, Output]) filePath(request *ExportRequest) string {
	name := exporter.config.name
	if name == "" {
		name = "export"
	}
	id := request.ID
	if id == "" {
		id = strconv.FormatInt(core.Now().UnixNano(), 10)
	}
	filename := name + "-" + id + "." + strings.ToLower(request.Format)
	prefix := strings.Trim(exporter.config.path, "/")
	if prefix == "" {
		return filename
	}
	return prefix + "/" + filename
}

// ExportField configures one export column.
type ExportField[Model any, Output any] struct {
	name  string
	title string
	set   func(c *Context[Model], row Output) (any, error)
}

// Title sets column title.
func (field *ExportField[Model, Output]) Title(value string) *ExportField[Model, Output] {
	field.title = value
	return field
}

// Set overrides column value.
func (field *ExportField[Model, Output]) Set(fn func(c *Context[Model], row Output) (any, error)) *ExportField[Model, Output] {
	field.set = fn
	return field
}

func (field *ExportField[Model, Output]) value(c *Context[Model], row Output) (any, error) {
	if field.set != nil {
		return field.set(c, row)
	}
	return fieldValue(row, field.name), nil
}

// ExportQueue stores async export callbacks.
type ExportQueue[Model any, Output any] struct {
	name   string
	job    string
	start  func(c *Context[Model], req *ExportRequest) (*ExportResult, error)
	done   func(ctx context.Context, req *ExportRequest, file *ExportFile) error
	failed func(ctx context.Context, req *ExportRequest, err error) error
}

// Job sets async export job name.
func (queue *ExportQueue[Model, Output]) Job(name string) *ExportQueue[Model, Output] {
	queue.job = name
	return queue
}

// Start sets request-time async export callback.
func (queue *ExportQueue[Model, Output]) Start(fn func(c *Context[Model], req *ExportRequest) (*ExportResult, error)) *ExportQueue[Model, Output] {
	queue.start = fn
	return queue
}

// Done sets async export success callback.
func (queue *ExportQueue[Model, Output]) Done(fn func(ctx context.Context, req *ExportRequest, file *ExportFile) error) *ExportQueue[Model, Output] {
	queue.done = fn
	return queue
}

// Failed sets async export failure callback.
func (queue *ExportQueue[Model, Output]) Failed(fn func(ctx context.Context, req *ExportRequest, err error) error) *ExportQueue[Model, Output] {
	queue.failed = fn
	return queue
}

func defaultExportFields[Model any, Output any]() []*ExportField[Model, Output] {
	var output Output
	valueType := reflect.TypeOf(output)
	for valueType != nil && valueType.Kind() == reflect.Pointer {
		valueType = valueType.Elem()
	}
	if valueType == nil || valueType.Kind() != reflect.Struct {
		return nil
	}
	fields := make([]*ExportField[Model, Output], 0, valueType.NumField())
	for i := 0; i < valueType.NumField(); i++ {
		field := valueType.Field(i)
		if field.PkgPath != "" {
			continue
		}
		name := jsonName(field)
		if name == "" {
			name = field.Name
		}
		if name == "-" {
			continue
		}
		fields = append(fields, &ExportField[Model, Output]{name: name, title: name})
	}
	return fields
}

func fieldValue(row any, name string) any {
	value := reflect.ValueOf(row)
	for value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		value = value.Elem()
	}
	if value.Kind() == reflect.Map {
		item := value.MapIndex(reflect.ValueOf(name))
		if item.IsValid() {
			return item.Interface()
		}
		return nil
	}
	if value.Kind() != reflect.Struct {
		return nil
	}
	valueType := value.Type()
	for i := 0; i < value.NumField(); i++ {
		field := valueType.Field(i)
		if field.PkgPath != "" {
			continue
		}
		if field.Name == name || jsonName(field) == name {
			return value.Field(i).Interface()
		}
	}
	return nil
}

func queryMap[Model any](c *Context[Model]) core.Map {
	if c == nil || c.Request() == nil || c.Request().URL == nil {
		return core.Map{}
	}
	values := c.Request().URL.Query()
	output := make(core.Map, len(values))
	for key, items := range values {
		switch len(items) {
		case 0:
			continue
		case 1:
			output[key] = items[0]
		default:
			output[key] = append([]string(nil), items...)
		}
	}
	return output
}

func exportHTTPRequest(ctx context.Context, request ExportRequest) *http.Request {
	values := url.Values{}
	for key, value := range request.Query {
		switch typed := value.(type) {
		case []string:
			for _, item := range typed {
				values.Add(key, item)
			}
		case []any:
			for _, item := range typed {
				values.Add(key, fmt.Sprint(item))
			}
		default:
			values.Set(key, fmt.Sprint(value))
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/?"+values.Encode(), nil)
	return req
}

type noopResponseWriter struct{}

func (noopResponseWriter) Header() http.Header            { return make(http.Header) }
func (noopResponseWriter) Write(body []byte) (int, error) { return len(body), nil }
func (noopResponseWriter) WriteHeader(int)                {}
