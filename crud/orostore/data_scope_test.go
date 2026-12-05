package orostore

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/runa/crud"
	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
)

func TestDataScopeOroFiltersActionsAndKeepsTheRequestedKey(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)
	for _, user := range []*storeUser{
		{Name: "charlie", Status: 1, RoleID: 1},
		{Name: "read-only", Status: 2, RoleID: 1},
		{Name: "excluded by business query", Status: 0, RoleID: 1},
	} {
		if _, err := db.Use[storeUser]().Create(t.Context(), user); err != nil {
			t.Fatal(err)
		}
	}

	registry := route.New()
	users := resource.New(route.NewGroup(registry, ""), "/users").Name("user")
	crud.New[storeUser](users, Store[storeUser](db)).
		Actions(crud.ListAction, crud.ShowAction, crud.CreateAction, crud.EditAction, crud.StoreAction, crud.DeleteAction).
		SoftDelete().Sort("id", "asc").Format(formatStoreUser).
		Query(func(c *crud.Context[storeUser], q *oro.ModelQuery[storeUser]) (*oro.ModelQuery[storeUser], error) {
			c.Set("query", "common")
			return q.Where("Name", "alice"), nil
		}).
		ListQuery(scopeTestBusinessQuery("list")).
		OneQuery(scopeTestBusinessQuery("one")).
		DataScope(func(c *crud.Context[storeUser], q *oro.ModelQuery[storeUser]) (*oro.ModelQuery[storeUser], error) {
			want := "common/one"
			read := c.Action == crud.ListAction || c.Action == crud.ShowAction || c.Action == crud.ExportAction
			if c.Action == crud.ListAction || c.Action == crud.ExportAction {
				want = "common/list"
			}
			if got := c.Get[string]("query"); got != want {
				return nil, fmt.Errorf("scope ran with query callbacks %q, want %q", got, want)
			}
			return q.Apply(testScopePolicy{write: !read}), nil
		}, func(c *crud.Context[storeUser], original *storeUser) error {
			if c.Model.RoleID != 1 || c.Model.Status != 1 {
				return c.Error(http.StatusForbidden, "candidate is outside write scope")
			}
			return nil
		}).
		Transform[storeUserOutput](transformStoreUser).
		Export[storeUserOutput](func(c *crud.Context[storeUser], model *storeUser) (storeUserOutput, error) {
		return transformStoreUser(c, model), nil
	}, func(e *crud.Exporter[storeUser, storeUserOutput]) error {
		e.Field("name")
		return nil
	})

	var list struct {
		Items []storeUserOutput `json:"items"`
		Meta  struct{ Total int }
	}
	decode(t, request(registry, http.MethodGet, "/users", nil), &list)
	if len(list.Items) != 3 || list.Meta.Total != 3 || list.Items[0].ID != 1 || list.Items[1].ID != 3 || list.Items[2].ID != 4 {
		t.Fatalf("scoped list = %+v", list)
	}
	var shown storeUserOutput
	decode(t, request(registry, http.MethodGet, "/users/4", nil), &shown)
	if shown.ID != 4 {
		t.Fatalf("detail returned wrong record: %+v", shown)
	}
	exported := request(registry, http.MethodGet, "/users/export", nil)
	rows, err := csv.NewReader(exported.Body).ReadAll()
	if exported.Code != http.StatusOK || err != nil || !reflect.DeepEqual(rows, [][]string{{"name"}, {"alice"}, {"charlie"}, {"read-only"}}) {
		t.Fatalf("export status=%d, rows=%v, error=%v", exported.Code, rows, err)
	}

	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/users/2", ""},
		{http.MethodGet, "/users/999", ""},
		{http.MethodPut, "/users/2", "name=denied"},
		{http.MethodPatch, "/users/2", "status=9"},
		{http.MethodPatch, "/users/2", ""},
		{http.MethodPatch, "/users/4", ""},
		{http.MethodDelete, "/users/2", ""},
	} {
		res := request(registry, tc.method, tc.path, bytes.NewBufferString(tc.body))
		if res.Code != http.StatusNotFound {
			t.Errorf("%s %s (%q): status=%d, body=%q", tc.method, tc.path, tc.body, res.Code, res.Body.String())
		}
	}
	decode(t, request(registry, http.MethodPatch, "/users/3", nil), &shown)
	if shown.ID != 3 || shown.Name != "charlie" {
		t.Fatalf("empty PATCH returned %+v", shown)
	}
	decode(t, request(registry, http.MethodPut, "/users/3", bytes.NewBufferString("name=edited")), &shown)
	if shown.ID != 3 || shown.Name != "edited" || scopedTestUser(t, db, 1).Name != "alice" {
		t.Fatalf("PUT did not limit the write to the requested ID: %+v", shown)
	}
	decode(t, request(registry, http.MethodPatch, "/users/3", bytes.NewBufferString("status=1")), &shown)
	if shown.ID != 3 {
		t.Fatalf("PATCH returned wrong record: %+v", shown)
	}

	if res := request(registry, http.MethodPost, "/users", bytes.NewBufferString("name=denied&role_id=2&status=1")); res.Code != http.StatusForbidden {
		t.Fatalf("denied create status=%d, body=%q", res.Code, res.Body.String())
	}
	decode(t, request(registry, http.MethodPost, "/users", bytes.NewBufferString("name=created&role_id=1&status=1")), &shown)
	if shown.Name != "created" || shown.ID == 0 {
		t.Fatalf("allowed create failed: %+v", shown)
	}

	if _, err := db.Use[storeUser]().Where("ID", 2).Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{http.MethodPut, "/users/2/restore", http.StatusNotFound},
		{http.MethodDelete, "/users/2/destroy", http.StatusNotFound},
		{http.MethodDelete, "/users/3", http.StatusOK},
		{http.MethodPut, "/users/3/restore", http.StatusOK},
		{http.MethodDelete, "/users/3", http.StatusOK},
		{http.MethodDelete, "/users/3/destroy", http.StatusOK},
	} {
		if res := request(registry, tc.method, tc.path, nil); res.Code != tc.status {
			t.Fatalf("%s %s: status=%d, body=%q", tc.method, tc.path, res.Code, res.Body.String())
		}
	}
	if alice, bob, charlie := scopedTestUser(t, db, 1), scopedTestUser(t, db, 2), scopedTestUser(t, db, 3); alice == nil || alice.DeletedAt.Valid || bob == nil || !bob.DeletedAt.Valid || charlie != nil {
		t.Fatalf("unexpected soft-delete results: alice=%+v bob=%+v charlie=%+v", alice, bob, charlie)
	}
}

func scopeTestBusinessQuery(which string) crud.QueryFunc[storeUser, *oro.ModelQuery[storeUser]] {
	return func(c *crud.Context[storeUser], q *oro.ModelQuery[storeUser]) (*oro.ModelQuery[storeUser], error) {
		c.Set("query", c.Get[string]("query")+"/"+which)
		return q.OrWhere("Status", ">", 0), nil
	}
}

// Exercise the style of protection that Aula attaches as an Oro finalizer.
type testScopePolicy struct{ write bool }

func (testScopePolicy) ApplyOro(*oro.ApplyContext) error { return nil }

func (scope testScopePolicy) AfterApplyOro(c *oro.ApplyContext) error {
	if !c.IsQueryMode() {
		return nil
	}
	if len(c.Spec.Where) > 0 {
		c.Spec.Where = []oro.Condition{oro.And(c.Spec.Where...)}
	}
	if err := c.Where("RoleID", 1); err != nil {
		return err
	}
	if scope.write {
		return c.Where("Status", 1)
	}
	return nil
}

func scopedTestUser(t *testing.T, db *oro.DB, id uint64) *storeUser {
	t.Helper()
	user, err := db.Use[storeUser]().WithDeleted().Where("ID", id).First(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func TestDataScopeOroRollsBackLostWriteMatches(t *testing.T) {
	for _, tc := range []struct {
		name, method, suffix, body string
		deleted, legacy            bool
	}{
		{name: "edit", method: http.MethodPut, body: "name=new"},
		{name: "patch", method: http.MethodPatch, body: "status=1"},
		{name: "delete", method: http.MethodDelete},
		{name: "restore", method: http.MethodPut, suffix: "/restore", deleted: true},
		{name: "destroy", method: http.MethodDelete, suffix: "/destroy", deleted: true},
		{name: "legacy delete still ignores zero rows", method: http.MethodDelete, legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			seedUsers(t, db)
			if tc.deleted {
				if _, err := db.Use[storeUser]().Where("ID", 1).Delete(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			registry := route.New()
			after := false
			builder := crud.New[storeUser](resource.New(route.NewGroup(registry, ""), "/users"), Store[storeUser](db)).
				Actions(crud.EditAction, crud.StoreAction, crud.DeleteAction).SoftDelete().Format(formatStoreUser).
				Before(func(c *crud.Context[storeUser]) error {
					// Simulate the row leaving scope after load, without a scheduling race.
					_, err := Database(c, db).Use[storeUser]().WithDeleted().Where("ID", c.Model.ID).
						Update(c.Request().Context(), oro.Map{"RoleID": 2})
					return err
				}).
				After(func(*crud.Context[storeUser]) error {
					after = true
					return nil
				})
			query := func(c *crud.Context[storeUser], q *oro.ModelQuery[storeUser]) (*oro.ModelQuery[storeUser], error) {
				return q.Where("RoleID", 1), nil
			}
			if tc.legacy {
				builder.OneQuery(query)
			} else {
				builder.DataScope(query, func(*crud.Context[storeUser], *storeUser) error { return nil })
			}
			res := request(registry, tc.method, "/users/1"+tc.suffix, bytes.NewBufferString(tc.body))
			wantStatus, wantRole := http.StatusNotFound, uint64(1)
			if tc.legacy {
				wantStatus, wantRole = http.StatusOK, 2
			}
			user := scopedTestUser(t, db, 1)
			if res.Code != wantStatus || after != tc.legacy || user == nil || user.RoleID != wantRole || user.DeletedAt.Valid != tc.deleted || user.Name != "alice" {
				t.Fatalf("status=%d, body=%q, after=%v, persisted=%+v", res.Code, res.Body.String(), after, user)
			}
		})
	}
}

func TestDataScopeOroKeepsZeroRowNoOpAndRollsBackMissingReadback(t *testing.T) {
	sqlDB, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	sqlDB.SetMaxOpenConns(1)
	db := newTestDBWithDriver(t, sqlite.Wrap(sqlDB))
	seedUsers(t, db)
	if _, err := sqlDB.ExecContext(t.Context(), `CREATE TRIGGER ignore_equal_name BEFORE UPDATE OF name ON orostore_users
		WHEN old.name = new.name BEGIN SELECT RAISE(IGNORE); END`); err != nil {
		t.Fatal(err)
	}
	registry := route.New()
	crud.New[storeUser](resource.New(route.NewGroup(registry, ""), "/users"), Store[storeUser](db)).
		Format(func(c *crud.Context[storeUser], f *crud.Formatter[storeUser]) {
			f.Field("name").To(&c.Model.Name)
			f.Field("role_id").To(&c.Model.RoleID)
		}).
		DataScope(func(c *crud.Context[storeUser], q *oro.ModelQuery[storeUser]) (*oro.ModelQuery[storeUser], error) {
			return q.Where("RoleID", 1), nil
		}, func(*crud.Context[storeUser], *storeUser) error { return nil })

	// The trigger makes SQLite report zero affected rows for this valid match,
	// like a MySQL connection counting changed, rather than matched, rows.
	if rows, err := db.Use[storeUser]().Where("ID", 1).Update(t.Context(), oro.Map{"Name": "alice"}); rows != 0 || err != nil {
		t.Fatalf("no-op fixture: rows=%d error=%v", rows, err)
	}
	res := request(registry, http.MethodPut, "/users/1", bytes.NewBufferString("name=alice"))
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "alice") {
		t.Fatalf("no-op PUT: status=%d, body=%q", res.Code, res.Body.String())
	}
	res = request(registry, http.MethodPut, "/users/1", bytes.NewBufferString("role_id=2"))
	if res.Code != http.StatusNotFound || scopedTestUser(t, db, 1).RoleID != 1 {
		t.Fatalf("write escaped the scope despite nil readback: status=%d, body=%q", res.Code, res.Body.String())
	}
}
