package crud

import (
	"context"
	"encoding/csv"
	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
	"github.com/duxweb/runa/storage"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

type streamingStore struct {
	*advancedStore
	afterBatch func()
}

func (s *streamingStore) Export(c *Context[userModel], q fakeQuery, batch int, emit func([]*userModel) error) error {
	item := userModel{}
	for _, id := range []string{"one", "two"} {
		item.ID = id
		if err := emit([]*userModel{&item}); err != nil {
			return err
		}
		s.afterBatch()
	}
	return nil
}

type exportDisk struct {
	storage.Disk
	data string
}

func (d *exportDisk) Put(ctx context.Context, path string, r io.Reader, opts ...storage.FileOption) error {
	bytes, err := io.ReadAll(r)
	d.data = string(bytes)
	return err
}
func (*exportDisk) URL(context.Context, string) (string, error) { return "", nil }

func TestExportConvertsBatchesBeforeStoreReusesModels(t *testing.T) {
	registry := route.New()
	response := httptest.NewRecorder()
	store := &streamingStore{advancedStore: newAdvancedStore(), afterBatch: func() {
		if !strings.Contains(response.Body.String(), "one") {
			t.Fatal("batch did not reach response")
		}
	}}
	disk := &exportDisk{}
	var exporter *Exporter[userModel, exportRow]
	builder := New(resource.New(registry.RouteGroup(), "/users").Name("user"), store).Actions(ListAction)
	builder.Export[exportRow](func(c *Context[userModel], m *userModel) (exportRow, error) { return exportRow{ID: m.ID}, nil }, func(e *Exporter[userModel, exportRow]) error {
		exporter = e
		e.Field("id").Title("ID")
		e.DiskResolver(func(*Context[userModel], string) (ExportDisk, error) { return disk, nil })
		return nil
	})
	registry.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/users/export", nil))
	records, err := csv.NewReader(response.Body).ReadAll()
	if err != nil || len(records) != 3 || records[1][0] != "one" || records[2][0] != "two" {
		t.Fatalf("csv: %q %v", records, err)
	}
	store.afterBatch = func() {}
	file, err := exporter.Run(t.Context(), builder, ExportRequest{ID: "test", Format: "csv"})
	if err != nil || disk.data != "ID\none\ntwo\n" || file.Size != int64(len(disk.data)) {
		t.Fatalf("disk: %+v %q %v", file, disk.data, err)
	}
}

func TestLegacyExportEncoderGetsCompleteTable(t *testing.T) {
	const format = "legacy-test"
	RegisterExportFormat(format, func(table ExportTable) ([]byte, string, error) {
		if len(table.Rows) != 2 || table.Rows[0][0] != "one" || table.Rows[1][0] != "two" {
			t.Fatalf("legacy table=%v", table)
		}
		return []byte("encoded"), "text/plain", nil
	})
	t.Cleanup(func() { formatRegistry.Lock(); delete(formatRegistry.exporters, format); formatRegistry.Unlock() })
	registry := route.New()
	store := &streamingStore{advancedStore: newAdvancedStore(), afterBatch: func() {}}
	builder := New(resource.New(registry.RouteGroup(), "/users").Name("user"), store).Actions(ListAction)
	builder.Export[exportRow](func(c *Context[userModel], m *userModel) (exportRow, error) { return exportRow{ID: m.ID}, nil }, func(e *Exporter[userModel, exportRow]) error {
		e.Field("id").Title("ID")
		return nil
	})
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, httptest.NewRequest("GET", "/users/export?format="+format, nil))
	if response.Body.String() != "encoded" {
		t.Fatal(response.Body.String())
	}
}
