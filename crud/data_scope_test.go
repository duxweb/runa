package crud

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
)

func TestDataScopeChecksFinalWrite(t *testing.T) {
	for _, tc := range []struct {
		action       Action
		method, path string
	}{
		{CreateAction, http.MethodPost, "/users"},
		{EditAction, http.MethodPut, "/users/1"},
		{StoreAction, http.MethodPatch, "/users/1"},
	} {
		for _, deny := range []bool{false, true} {
			label := string(tc.action) + "/allowed"
			if deny {
				label = string(tc.action) + "/denied"
			}
			t.Run(label, func(t *testing.T) {
				registry := route.New()
				store := newFakeStore()
				var calls []string
				New(resource.New(route.NewGroup(registry, ""), "/users"), store).
					Actions(tc.action).
					DataScope(func(c *Context[userModel], query fakeQuery) (fakeQuery, error) {
						calls = append(calls, "scope")
						if c.Action != tc.action {
							t.Errorf("scope action = %q, want %q", c.Action, tc.action)
						}
						return query, nil
					}, func(c *Context[userModel], original *userModel) error {
						calls = append(calls, "check")
						if c.Action != tc.action || c.Model.Name != "formatted" || c.Model.Status != 9 {
							t.Errorf("check got action=%q, final model=%+v", c.Action, c.Model)
						}
						if tc.action == CreateAction {
							if original != nil {
								t.Errorf("create original = %+v, want nil", original)
							}
						} else if original == nil || *original != (userModel{ID: "1", Name: "old", Status: 1}) {
							t.Errorf("update original = %+v", original)
						}
						if deny {
							return c.Error(http.StatusForbidden, "write denied")
						}
						return nil
					}).
					Format(func(c *Context[userModel], f *Formatter[userModel]) {
						calls = append(calls, "format")
						f.Field("name").To(&c.Model.Name).Actions(tc.action)
					}).
					Before(func(c *Context[userModel]) error {
						calls = append(calls, "before")
						c.Model.Status = 9
						return nil
					}).
					After(func(c *Context[userModel]) error {
						calls = append(calls, "after")
						return nil
					})

				req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"name":"formatted"}`))
				req.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				registry.Handler().ServeHTTP(response, req)
				wantStatus := http.StatusOK
				wantCalls := []string{"format", "before", "check"}
				if tc.action != CreateAction {
					wantCalls = append([]string{"scope"}, wantCalls...)
				}
				if deny {
					wantStatus = http.StatusForbidden
					if store.created != 0 || store.edited != 0 || len(store.stored) != 0 {
						t.Errorf("denied request wrote to store: %+v", store)
					}
				} else {
					wantCalls = append(wantCalls, "after")
					id := "1"
					if tc.action == CreateAction {
						id = "3"
					}
					if model := store.items[id]; model == nil || model.Name != "formatted" || model.Status != 9 {
						t.Errorf("persisted model = %+v", model)
					}
				}
				if response.Code != wantStatus || !reflect.DeepEqual(calls, wantCalls) {
					t.Fatalf("status=%d, body=%q, callbacks=%v; want status=%d, callbacks=%v", response.Code, response.Body.String(), calls, wantStatus, wantCalls)
				}
			})
		}
	}
}

func TestDataScopeSnapshotsNestedValues(t *testing.T) {
	type record struct {
		Owner   *int
		Members map[string]any
		Self    *record
	}
	owner := 1
	current := &record{Owner: &owner, Members: map[string]any{"teams": []int{3}}}
	current.Self = current
	current.Members["cycle"] = current.Members
	builder := (&Builder[record, struct{}]{}).DataScope(
		func(c *Context[record], query struct{}) (struct{}, error) { return query, nil },
		func(*Context[record], *record) error { return nil },
	)
	original := builder.snapshotWriteModel(current)
	owner = 2
	current.Members["teams"].([]int)[0] = 4
	delete(current.Members, "cycle")
	if original.Self != original || *original.Owner != 1 || original.Members["teams"].([]int)[0] != 3 {
		t.Fatalf("snapshot shares mutable data with the edited record")
	}
	if original.Members["cycle"].(map[string]any)["teams"].([]int)[0] != 3 {
		t.Fatal("snapshot lost the map cycle")
	}
}

func TestDataScopeRejectsUnsupportedActionsAndWorker(t *testing.T) {
	registry := route.New()
	store := newAdvancedStore()
	var exporter *Exporter[userModel, exportRow]
	builder := New(resource.New(route.NewGroup(registry, ""), "/users").Name("users"), store).
		Init(func(*Context[userModel]) error {
			t.Error("blocked action ran Init")
			return nil
		}).
		Batch(func(*Context[userModel], BatchRequest) (any, error) {
			t.Error("blocked batch executed")
			return nil, nil
		}).
		Import(func(*Context[userModel], *Importer[userModel]) error {
			t.Error("blocked import executed")
			return nil
		}, nil).
		Export[exportRow](nil, func(e *Exporter[userModel, exportRow]) error {
		exporter = e.Queue("exports", func(q *ExportQueue[userModel, exportRow]) error {
			q.Start(func(*Context[userModel], *ExportRequest) (*ExportResult, error) {
				t.Error("blocked export queued work")
				return nil, nil
			}).Failed(func(context.Context, *ExportRequest, error) error {
				t.Error("blocked worker ran its failed callback")
				return nil
			})
			return nil
		}).Dispatch(func(context.Context, string, string, ExportRequest) (string, error) {
			t.Error("blocked export dispatched work")
			return "", nil
		})
		return nil
	}).
		DataScope(func(c *Context[userModel], q fakeQuery) (fakeQuery, error) {
			t.Errorf("blocked action %q reached query", c.Action)
			return q, nil
		}, nil)

	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/users/batch"},
		{http.MethodPost, "/users/import"},
		{http.MethodGet, "/users/export"},
	} {
		response := httptest.NewRecorder()
		registry.Handler().ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
		if response.Code != http.StatusForbidden {
			t.Errorf("%s %s: status=%d, body=%q", tc.method, tc.path, response.Code, response.Body.String())
		}
	}
	if file, err := exporter.Run(t.Context(), builder, ExportRequest{Format: "csv"}); file != nil || route.ErrorStatus(err) != http.StatusForbidden || store.exported {
		t.Fatalf("worker: file=%+v, error=%v, exported=%v", file, err, store.exported)
	}
}

func TestDataScopeRejectsDuplicateRegistration(t *testing.T) {
	builder := &Builder[userModel, fakeQuery]{}
	query := func(c *Context[userModel], query fakeQuery) (fakeQuery, error) { return query, nil }
	builder.DataScope(query, nil)
	defer func() {
		if recover() == nil {
			t.Error("a second registration replaced the data scope")
		}
	}()
	builder.DataScope(query, nil)
}
