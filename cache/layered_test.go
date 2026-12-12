package cache

import (
	"context"
	"slices"
	"testing"
	"time"
)

type countingBatchDriver struct {
	Driver
	reads  [][]string
	writes int
}

func (d *countingBatchDriver) GetMany(ctx context.Context, keys []string) (map[string][]byte, []string, error) {
	d.reads = append(d.reads, slices.Clone(keys))
	return d.Driver.GetMany(ctx, keys)
}
func (d *countingBatchDriver) SetMany(ctx context.Context, values map[string][]byte, ttl time.Duration) error {
	d.writes++
	return d.Driver.SetMany(ctx, values, ttl)
}

func TestLayeredCacheBatchesMissesAndBackfills(t *testing.T) {
	ctx := t.Context()
	l1 := &countingBatchDriver{Driver: MemoryDriver()}
	l2 := &countingBatchDriver{Driver: MemoryDriver()}
	store := LayeredDriver(l1, l2)
	if err := store.SetMany(ctx, map[string][]byte{"a": []byte("first"), "b": []byte("second")}, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := l1.Delete(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	values, missing, err := store.GetMany(ctx, []string{"a", "b", "c", "a", "c"})
	if err != nil || string(values["a"]) != "first" || string(values["b"]) != "second" || !slices.Equal(missing, []string{"c", "c"}) {
		t.Fatalf("values=%v missing=%v err=%v", values, missing, err)
	}
	if len(l1.reads) != 1 || len(l2.reads) != 1 || !slices.Equal(l2.reads[0], []string{"b", "c", "c"}) || l1.writes != 2 || l2.writes != 1 {
		t.Fatalf("l1 reads=%v writes=%d l2 reads=%v writes=%d", l1.reads, l1.writes, l2.reads, l2.writes)
	}
	if stats := store.Stats(ctx); stats.Hit != 3 || stats.Miss != 2 || stats.Set != 2 {
		t.Fatalf("stats=%+v", stats)
	}
	if _, _, err := store.GetMany(ctx, []string{"a", "b"}); err != nil || len(l2.reads) != 1 {
		t.Fatalf("backfill missed: %v", err)
	}
}
