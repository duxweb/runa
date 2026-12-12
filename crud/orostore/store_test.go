package orostore

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/duxweb/oro"
	"github.com/duxweb/oro/driver/sqlite"
	"github.com/duxweb/oro/extensions/softdelete"
	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/crud"
	"github.com/duxweb/runa/crud/filter"
	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
	_ "modernc.org/sqlite"
)

type storeUser struct {
	oro.Model
	softdelete.SoftDeleteFields
	Name   string
	Email  string
	Status int
	RoleID uint64
}

func (storeUser) Define(s *oro.SchemaBuilder) {
	s.Table("orostore_users")
	s.Field("Name").String()
	s.Field("Email").String()
	s.Field("Status").Int()
	s.Field("RoleID").UnsignedBigInt()
}

func (user storeUser) Role() oro.Relation {
	return oro.BelongsTo(user, "Role", "storeRole").
		ForeignKey("RoleID").
		ReferenceKey("ID")
}

type storeRole struct {
	oro.Model
	Name string
}

func (storeRole) Define(s *oro.SchemaBuilder) {
	s.Table("orostore_roles")
	s.Field("Name").String()
}

type storeUserOutput struct {
	ID     uint64 `json:"id"`
	Name   string `json:"name"`
	Email  string `json:"email"`
	Status int    `json:"status"`
	Role   string `json:"role,omitempty"`
}

func TestOroStoreCrudFlow(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)

	registry := route.New()
	users := resource.New(route.NewGroup(registry, ""), "/users").Name("user").Summary("用户")
	crud.New[storeUser](users, Store[storeUser](db)).
		Actions(crud.ListAction, crud.ShowAction, crud.CreateAction, crud.EditAction, crud.StoreAction, crud.DeleteAction).
		Key("id").
		Page(2, 10).
		Sort("id", "asc").
		SortFields(crud.SortField{Name: "name"}).
		Filters(
			filter.Eq[int]("status"),
			filter.Like("name"),
		).
		Relations("Role").
		Format(formatStoreUser).
		Transform[storeUserOutput](transformStoreUser)

	list := request(registry, http.MethodGet, "/users?status=1&name=ali", nil)
	var listBody struct {
		Items []storeUserOutput `json:"items"`
		Meta  core.Map          `json:"meta"`
	}
	decode(t, list, &listBody)
	if len(listBody.Items) != 1 || listBody.Items[0].Role != "admin" || int(listBody.Meta["total"].(float64)) != 1 {
		t.Fatalf("list = %#v", listBody)
	}

	show := request(registry, http.MethodGet, "/users/1", nil)
	var shown storeUserOutput
	decode(t, show, &shown)
	if shown.ID != 1 || shown.Name != "alice" || shown.Role != "admin" {
		t.Fatalf("show = %#v", shown)
	}

	create := request(registry, http.MethodPost, "/users", bytes.NewBufferString("name=cindy&email=cindy@example.com&status=1&role_id=1"))
	var created storeUserOutput
	decode(t, create, &created)
	if created.ID == 0 || created.Name != "cindy" {
		t.Fatalf("created = %#v", created)
	}

	edit := request(registry, http.MethodPut, "/users/1", bytes.NewBufferString("name=alice2&email=alice2@example.com&status=2&role_id=2"))
	var edited storeUserOutput
	decode(t, edit, &edited)
	if edited.Name != "alice2" || edited.Status != 2 || edited.Role != "guest" {
		t.Fatalf("edited = %#v", edited)
	}

	store := request(registry, http.MethodPatch, "/users/1", bytes.NewBufferString("status=3"))
	var stored storeUserOutput
	decode(t, store, &stored)
	if stored.Name != "alice2" || stored.Status != 3 {
		t.Fatalf("stored = %#v", stored)
	}

	deleted := request(registry, http.MethodDelete, "/users/2", nil)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%q", deleted.Code, deleted.Body.String())
	}
	hidden, err := db.Use[storeUser]().Where("ID", 2).First(t.Context())
	if err != nil {
		t.Fatalf("query hidden: %v", err)
	}
	if hidden != nil {
		t.Fatalf("soft-deleted user should be hidden: %#v", hidden)
	}
}

func TestOroStoreSoftDeleteActions(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)

	registry := route.New()
	users := resource.New(route.NewGroup(registry, ""), "/users").Name("user")
	crud.New[storeUser](users, Store[storeUser](db)).
		Actions(crud.ListAction).
		SoftDelete().
		Transform[storeUserOutput](transformStoreUser)

	if res := request(registry, http.MethodDelete, "/users/2", nil); res.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%q", res.Code, res.Body.String())
	}
	restore := request(registry, http.MethodPut, "/users/2/restore", nil)
	var restored storeUserOutput
	decode(t, restore, &restored)
	if restored.ID != 2 || restored.Name != "bob" {
		t.Fatalf("restored = %#v", restored)
	}
	if res := request(registry, http.MethodDelete, "/users/2", nil); res.Code != http.StatusOK {
		t.Fatalf("delete again status=%d body=%q", res.Code, res.Body.String())
	}
	destroy := request(registry, http.MethodDelete, "/users/2/destroy", nil)
	if destroy.Code != http.StatusOK {
		t.Fatalf("destroy status=%d body=%q", destroy.Code, destroy.Body.String())
	}
	withDeleted, err := db.Use[storeUser]().WithDeleted().Where("ID", 2).First(t.Context())
	if err != nil {
		t.Fatalf("query destroyed: %v", err)
	}
	if withDeleted != nil {
		t.Fatalf("destroyed user exists: %#v", withDeleted)
	}
}

func TestOroStoreExportAndScroll(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)

	registry := route.New()
	users := resource.New(route.NewGroup(registry, ""), "/users").Name("user")
	crud.New[storeUser](users, Store[storeUser](db)).
		Actions(crud.ListAction).
		Scroll(1, 2).
		Sort("id", "asc").
		Export[storeUserOutput](func(c *crud.Context[storeUser], model *storeUser) (storeUserOutput, error) {
		return transformStoreUser(c, model), nil
	}, func(exporter *crud.Exporter[storeUser, storeUserOutput]) error {
		exporter.Name("users").Formats("csv").Batch(1)
		exporter.Field("id").Title("ID")
		exporter.Field("name").Title("Name")
		return nil
	}).
		Transform[storeUserOutput](transformStoreUser)

	scroll := request(registry, http.MethodGet, "/users?limit=1", nil)
	var scrollBody struct {
		Items []storeUserOutput `json:"items"`
		Meta  core.Map          `json:"meta"`
	}
	decode(t, scroll, &scrollBody)
	if len(scrollBody.Items) != 1 || scrollBody.Meta["next"] == "" {
		t.Fatalf("scroll = %#v", scrollBody)
	}
	firstID := scrollBody.Items[0].ID
	next := scrollBody.Meta["next"].(string)
	decode(t, request(registry, http.MethodGet, "/users?limit=1&cursor="+next, nil), &scrollBody)
	if len(scrollBody.Items) != 1 || scrollBody.Items[0].Name != "bob" || scrollBody.Items[0].ID == firstID || scrollBody.Meta["next"] != "" {
		t.Fatalf("second scroll page = %#v", scrollBody)
	}

	exported := request(registry, http.MethodGet, "/users/export", nil)
	if exported.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%q", exported.Code, exported.Body.String())
	}
	reader := csv.NewReader(bytes.NewReader(exported.Body.Bytes()))
	rows, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("csv: %v", err)
	}
	if len(rows) != 3 || rows[0][0] != "ID" || rows[1][1] != "alice" {
		t.Fatalf("rows = %#v", rows)
	}
}

func TestOroStoreScrollKeyOrdering(t *testing.T) {
	for _, direction := range []string{"", "asc", "desc"} {
		t.Run("sort="+direction, func(t *testing.T) {
			db := newTestDB(t)
			seedUsers(t, db)
			registry := route.New()
			users := resource.New(route.NewGroup(registry, ""), "/users").Name("user")
			builder := crud.New[storeUser](users, Store[storeUser](db)).
				Actions(crud.ListAction).Scroll(1, 2).
				Transform[storeUserOutput](transformStoreUser)
			if direction != "" {
				builder.Sort("id", direction)
			}
			want := []string{"alice", "bob"}
			if direction == "desc" {
				want = []string{"bob", "alice"}
			}
			cursor := ""
			for index, name := range want {
				var body struct {
					Items []storeUserOutput `json:"items"`
					Meta  core.ScrollMeta   `json:"meta"`
				}
				decode(t, request(registry, http.MethodGet, "/users?limit=1&cursor="+cursor, nil), &body)
				if len(body.Items) != 1 || body.Items[0].Name != name {
					t.Fatalf("page %d = %#v", index+1, body)
				}
				cursor = body.Meta.Next
				if (cursor == "") != (index == len(want)-1) {
					t.Fatalf("page %d cursor = %q", index+1, cursor)
				}
			}
		})
	}
}

func TestOroStoreMissingKeyDoesNotDeleteAllRows(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)

	registry := route.New()
	users := resource.New(route.NewGroup(registry, ""), "/users").Name("user")
	crud.New[storeUser](users, Store[storeUser](db)).
		Actions(crud.DeleteAction).
		Transform[storeUserOutput](transformStoreUser)

	response := request(registry, http.MethodDelete, "/users/", nil)
	if response.Code == http.StatusOK {
		t.Fatalf("expected error, body=%q", response.Body.String())
	}
	total, err := db.Use[storeUser]().Count(t.Context())
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if total != 2 {
		t.Fatalf("total = %d", total)
	}
}

func TestOroStoreLikeEscapesWildcards(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)
	role, err := db.Use[storeRole]().Where("Name", "admin").First(t.Context())
	if err != nil {
		t.Fatalf("role: %v", err)
	}
	if _, err := db.Use[storeUser]().Create(t.Context(), &storeUser{Name: "100%_ok", Email: "literal@example.com", Status: 1, RoleID: role.ID}); err != nil {
		t.Fatalf("create literal: %v", err)
	}
	if _, err := db.Use[storeUser]().Create(t.Context(), &storeUser{Name: "100xxok", Email: "wildcard@example.com", Status: 1, RoleID: role.ID}); err != nil {
		t.Fatalf("create wildcard: %v", err)
	}

	registry := route.New()
	users := resource.New(route.NewGroup(registry, ""), "/users").Name("user")
	crud.New[storeUser](users, Store[storeUser](db)).
		Actions(crud.ListAction).
		Filters(filter.Like("name")).
		Transform[storeUserOutput](transformStoreUser)

	like := request(registry, http.MethodGet, "/users?name=100%25_ok", nil)
	var likeBody struct {
		Items []storeUserOutput `json:"items"`
		Meta  core.Map          `json:"meta"`
	}
	decode(t, like, &likeBody)
	if len(likeBody.Items) != 1 || likeBody.Items[0].Name != "100%_ok" {
		t.Fatalf("like body = %#v", likeBody)
	}
}

func formatStoreUser(c *crud.Context[storeUser], f *crud.Formatter[storeUser]) {
	f.Field("name").To(&c.Model.Name)
	f.Field("email").To(&c.Model.Email)
	f.Field("status").To(&c.Model.Status).Actions(crud.CreateAction, crud.EditAction, crud.StoreAction)
	f.Field("role_id").To(&c.Model.RoleID)
}

func transformStoreUser(c *crud.Context[storeUser], user *storeUser) storeUserOutput {
	output := storeUserOutput{
		ID:     user.ID,
		Name:   user.Name,
		Email:  user.Email,
		Status: user.Status,
	}
	role, err := user.Role().One[storeRole]()
	if err == nil && role != nil {
		output.Role = role.Name
	}
	return output
}

func newTestDB(t *testing.T) *oro.DB {
	t.Helper()
	return newTestDBWithDriver(t, sqlite.Open(":memory:"))
}

func newTestDBWithDriver(t *testing.T, driver oro.Driver) *oro.DB {
	t.Helper()
	db, err := oro.Open(oro.Config{
		Default: "default",
		Connections: map[string]oro.ConnectionConfig{
			"default": {Driver: driver},
		},
	})
	if err != nil {
		t.Fatalf("open oro: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(t.Context()); err != nil {
			t.Fatalf("close oro: %v", err)
		}
	})
	if err := db.Register(storeUser{}, storeRole{}); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := db.Sync(t.Context()); err != nil {
		t.Fatalf("sync: %v", err)
	}
	return db
}

func seedUsers(t *testing.T, db *oro.DB) {
	t.Helper()
	admin, err := db.Use[storeRole]().Create(t.Context(), &storeRole{Name: "admin"})
	if err != nil {
		t.Fatalf("create role admin: %v", err)
	}
	guest, err := db.Use[storeRole]().Create(t.Context(), &storeRole{Name: "guest"})
	if err != nil {
		t.Fatalf("create role guest: %v", err)
	}
	if _, err := db.Use[storeUser]().Create(t.Context(), &storeUser{Name: "alice", Email: "alice@example.com", Status: 1, RoleID: admin.ID}); err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if _, err := db.Use[storeUser]().Create(t.Context(), &storeUser{Name: "bob", Email: "bob@example.com", Status: 2, RoleID: guest.ID}); err != nil {
		t.Fatalf("create bob: %v", err)
	}
}

func request(registry *route.Registry, method string, path string, body *bytes.Buffer) *httptest.ResponseRecorder {
	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		reader = bytes.NewReader(body.Bytes())
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res := httptest.NewRecorder()
	registry.Handler().ServeHTTP(res, req)
	return res
}

func decode(t *testing.T, response *httptest.ResponseRecorder, target any) {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d body=%q", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), target); err != nil {
		t.Fatalf("decode %q: %v", response.Body.String(), err)
	}
}

type storeNode struct {
	oro.Model
	Name     string `json:"name"`
	ParentID uint64 `json:"parent_id"`
	Sort     int    `json:"sort"`
}

func (storeNode) Define(s *oro.SchemaBuilder) {
	s.Table("orostore_nodes")
	s.Field("Name").String()
	s.Field("ParentID").UnsignedBigInt()
	s.Field("Sort").Int()
}

func TestOroStorePaginatedTree(t *testing.T) {
	db := newTestDB(t)
	if err := db.Register(storeNode{}); err != nil {
		t.Fatalf("register storeNode: %v", err)
	}
	if err := db.Sync(t.Context()); err != nil {
		t.Fatalf("sync storeNode: %v", err)
	}

	rootB, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "Root B", Sort: 2})
	if err != nil {
		t.Fatal(err)
	}
	rootA, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "Root A", Sort: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "Root C", Sort: 3}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "A-Child-2", ParentID: rootA.ID, Sort: 2}); err != nil {
		t.Fatal(err)
	}
	aChild1, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "A-Child-1", ParentID: rootA.ID, Sort: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "A-Grandchild", ParentID: aChild1.ID, Sort: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Use[storeNode]().Create(t.Context(), &storeNode{Name: "B-Child-1", ParentID: rootB.ID, Sort: 1}); err != nil {
		t.Fatal(err)
	}

	type storeNodeOutput struct {
		ID       uint64 `json:"id"`
		Name     string `json:"name"`
		ParentID uint64 `json:"parent_id"`
		Sort     int    `json:"sort"`
	}

	registry := route.New()
	nodes := resource.New(route.NewGroup(registry, ""), "/nodes").Name("node")
	crud.New[storeNode](nodes, Store[storeNode](db)).
		Actions(crud.ListAction).
		ListDataField("data").
		Page(2, 10).
		Sort("sort", "asc").
		Sort("id", "asc").
		Filters(filter.Like("name")).
		ListQuery(func(ctx *crud.Context[storeNode], query *oro.ModelQuery[storeNode]) (*oro.ModelQuery[storeNode], error) {
			if kw := ctx.Request().URL.Query().Get("keyword"); kw != "" {
				ctx.MarkFiltered()
				return query.Where(oro.Field("Name").Contains(kw)), nil
			}
			return query, nil
		}).
		Transform[storeNodeOutput](func(_ *crud.Context[storeNode], model *storeNode) storeNodeOutput {
		return storeNodeOutput{ID: model.ID, Name: model.Name, ParentID: model.ParentID, Sort: model.Sort}
	}).
		Tree(crud.TreeOptions{ID: "id", ParentID: "parent_id", Children: "children", Paginate: true})

	type treePayload struct {
		Data []core.Map `json:"data"`
		Meta core.Map   `json:"meta"`
	}

	// Page 1: 2 roots sorted by sort asc, each carrying its full descendant subtree.
	var page1 treePayload
	decode(t, request(registry, http.MethodGet, "/nodes?page=1&page_size=2", nil), &page1)
	if total := int(page1.Meta["total"].(float64)); total != 3 {
		t.Fatalf("page1 total = %d, want 3 roots", total)
	}
	if len(page1.Data) != 2 || page1.Data[0]["name"] != "Root A" || page1.Data[1]["name"] != "Root B" {
		t.Fatalf("page1 roots = %#v", page1.Data)
	}
	aChildren := page1.Data[0]["children"].([]any)
	if len(aChildren) != 2 || aChildren[0].(map[string]any)["name"] != "A-Child-1" || aChildren[1].(map[string]any)["name"] != "A-Child-2" {
		t.Fatalf("Root A children = %#v", aChildren)
	}
	grandChildren := aChildren[0].(map[string]any)["children"].([]any)
	if len(grandChildren) != 1 || grandChildren[0].(map[string]any)["name"] != "A-Grandchild" {
		t.Fatalf("A-Child-1 children = %#v", grandChildren)
	}
	bChildren := page1.Data[1]["children"].([]any)
	if len(bChildren) != 1 || bChildren[0].(map[string]any)["name"] != "B-Child-1" {
		t.Fatalf("Root B children = %#v", bChildren)
	}

	// Page 2: remaining root with empty children.
	var page2 treePayload
	decode(t, request(registry, http.MethodGet, "/nodes?page=2&page_size=2", nil), &page2)
	if total := int(page2.Meta["total"].(float64)); total != 3 || len(page2.Data) != 1 || page2.Data[0]["name"] != "Root C" {
		t.Fatalf("page2 = %#v", page2)
	}

	// Page 3: empty page.
	var page3 treePayload
	decode(t, request(registry, http.MethodGet, "/nodes?page=3&page_size=2", nil), &page3)
	if total := int(page3.Meta["total"].(float64)); total != 3 || len(page3.Data) != 0 {
		t.Fatalf("page3 = %#v", page3)
	}

	// Filtered list (standard filter) finds nested descendants directly.
	var filtered treePayload
	decode(t, request(registry, http.MethodGet, "/nodes?name=Grandchild", nil), &filtered)
	if total := int(filtered.Meta["total"].(float64)); total != 1 || len(filtered.Data) != 1 || filtered.Data[0]["name"] != "A-Grandchild" {
		t.Fatalf("filtered = %#v", filtered)
	}

	// Custom ListQuery search (using MarkFiltered) finds nested descendants directly.
	var searched treePayload
	decode(t, request(registry, http.MethodGet, "/nodes?keyword=B-Child", nil), &searched)
	if total := int(searched.Meta["total"].(float64)); total != 1 || len(searched.Data) != 1 || searched.Data[0]["name"] != "B-Child-1" {
		t.Fatalf("searched = %#v", searched)
	}
}

func TestModelFieldValueNilEmbeddedPointerDoesNotPanic(t *testing.T) {
	type Embedded struct {
		ID int64
	}
	type Holder struct {
		*Embedded
		Name string
	}
	field, ok := reflect.TypeOf(Holder{}).FieldByName("ID")
	if !ok {
		t.Fatal("expected embedded ID field")
	}
	got := modelFieldValue(&Holder{Name: "nil-embedded"}, field.Index)
	if got.IsValid() {
		t.Fatalf("expected invalid reflect.Value for nil embedded pointer, got %#v", got)
	}
}

func TestOroStoreListProtocolAndCustomKey(t *testing.T) {
	db := newTestDB(t)
	seedUsers(t, db)
	registry := route.New()
	builder := crud.New(resource.New(registry.RouteGroup(), "/users").Name("users"), Store[storeUser](db)).
		Sort("id", "asc").SortFields(crud.SortField{Name: "name", Field: "Name"}).
		Filters(filter.In[uint64]("ids").Field("ID"), filter.Between[int]("range").Field("Status")).
		Transform[storeUserOutput](transformStoreUser)
	params := map[string]bool{}
	for _, field := range builder.Route(crud.ListAction).SchemaDef.InputFields {
		params[field.Name] = true
	}
	for _, name := range []string{"sort", "name_sort", "ids", "ids[]", "range", "range[]"} {
		if !params[name] {
			t.Fatalf("missing list parameter %s", name)
		}
	}
	show := builder.Route(crud.ShowAction).Meta("custom", true)
	builder.Key("Name")
	if show != builder.Route(crud.ShowAction) || !show.MetaAs[bool]("custom") || show.SchemaDef.InputFields[0].Name != "Name" {
		t.Fatal("custom key did not preserve route metadata")
	}
	var one storeUserOutput
	decode(t, request(registry, "GET", "/users/bob", nil), &one)
	if one.Name != "bob" {
		t.Fatal(one)
	}
	for raw, want := range map[string][]uint64{
		"ids=2":                      {2},
		"range=1,1":                  {1},
		"ids%5B%5D=2":                {2},
		"sort=-name":                 {2, 1},
		"ids[]=1&ids[]=2&sort=-name": {2, 1},
		"sort=unknown,-name,name":    {2, 1},
		"name_sort=desc":             {2, 1},
	} {
		var data struct{ Items []storeUserOutput }
		decode(t, request(registry, "GET", "/users?"+raw, nil), &data)
		got := []uint64{}
		for _, row := range data.Items {
			got = append(got, row.ID)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %v, want %v", raw, got, want)
		}
	}
}
