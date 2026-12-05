package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/duxweb/runa/ai/vector"
	_ "modernc.org/sqlite"
)

func TestSQLiteStoreUpsertsAndRanksVectors(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := &Store{DB: db, Dialect: SQLite}
	ctx := context.Background()
	if err := store.CreateCollection(ctx, "knowledge/one", 2); err != nil {
		t.Fatal(err)
	}
	points := []vector.Point{
		{ID: "far", Vector: []float32{0, 1}, Text: "far", Metadata: map[string]any{"page": 2}},
		{ID: "near", Vector: []float32{1, 0.01}, Text: "near", Metadata: map[string]any{"page": 1}},
	}
	if err := store.Upsert(ctx, "knowledge/one", points); err != nil {
		t.Fatal(err)
	}
	results, err := store.Search(ctx, "knowledge/one", []float32{1, 0}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].ID != "near" || results[0].Text != "near" || results[0].Metadata["page"] != float64(1) {
		t.Fatalf("results = %#v", results)
	}
	if err := store.Upsert(ctx, "knowledge/one", []vector.Point{{ID: "wrong", Vector: []float32{1}, Text: "wrong"}}); !errors.Is(err, vector.ErrDimensionMismatch) {
		t.Fatalf("upsert dimension mismatch = %v", err)
	}
	if _, err := store.Search(ctx, "knowledge/one", []float32{1}, 10); !errors.Is(err, vector.ErrDimensionMismatch) {
		t.Fatalf("query dimension mismatch = %v", err)
	}
	if err := store.Delete(ctx, "knowledge/one", []string{"far"}); err != nil {
		t.Fatal(err)
	}
	results, err = store.Search(ctx, "knowledge/one", []float32{1, 0}, 10)
	if err != nil || len(results) != 1 || results[0].ID != "near" {
		t.Fatalf("results after point deletion = %#v, %v", results, err)
	}
	if err := store.DeleteCollection(ctx, "knowledge/one"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Search(ctx, "knowledge/one", []float32{1, 0}, 10); err == nil {
		t.Fatal("search succeeded after collection deletion")
	}
}

func TestSQLiteStoreRejectsInvalidCollection(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := &Store{DB: db, Dialect: SQLite}
	if err := store.CreateCollection(context.Background(), "", 2); !errors.Is(err, vector.ErrInvalidCollection) {
		t.Fatalf("invalid collection = %v", err)
	}
}

func TestSQLiteStoreBatchedDeleteTopKAndPrefix(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := &Store{DB: db, Dialect: SQLite, TablePrefix: "kb_"}
	ctx := context.Background()
	if err := store.CreateCollection(ctx, "bulk", 2); err != nil {
		t.Fatal(err)
	}
	points := make([]vector.Point, 1150)
	deleteIDs := make([]string, 0, 1145)
	for index := range points {
		id := fmt.Sprintf("p-%04d", index)
		points[index] = vector.Point{ID: id, Vector: []float32{float32(index + 1), 1}, Text: id}
		if index < 1145 {
			deleteIDs = append(deleteIDs, id)
		}
	}
	if err := store.Upsert(ctx, "bulk", points); err != nil {
		t.Fatal(err)
	}
	top3, err := store.Search(ctx, "bulk", []float32{1, 0}, 3)
	if err != nil || len(top3) != 3 || top3[0].ID != "p-1149" || top3[1].ID != "p-1148" || top3[2].ID != "p-1147" {
		t.Fatalf("top3 = %#v, %v", top3, err)
	}
	if err := store.Delete(ctx, "bulk", deleteIDs); err != nil {
		t.Fatalf("batched delete >1000 ids failed: %v", err)
	}
	remaining, err := store.Search(ctx, "bulk", []float32{1, 0}, 10)
	if err != nil || len(remaining) != 5 {
		t.Fatalf("remaining = %#v, %v", remaining, err)
	}
	bad := &Store{DB: db, Dialect: SQLite, TablePrefix: "bad;prefix"}
	if err := bad.CreateCollection(ctx, "bulk", 2); err == nil {
		t.Fatal("invalid table prefix was accepted")
	}
}
