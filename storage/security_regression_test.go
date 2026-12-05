package storage

import (
	"context"
	"testing"
)

func TestCleanPathRejectsTraversalAndBackslash(t *testing.T) {
	bad := []string{
		"",
		".",
		"..",
		"../secret",
		"a/..",
		"a/../b",
		`a\b`,
		`a\..\b`,
	}
	for _, item := range bad {
		if got, err := CleanPath(item); err == nil {
			t.Fatalf("CleanPath(%q) = %q, want error", item, got)
		}
	}
	if got := CleanPrefix("a/.."); got != "" {
		t.Fatalf("CleanPrefix(a/..) = %q, want empty", got)
	}
	if got := CleanPrefix(`a\b`); got != "" {
		t.Fatalf("CleanPrefix(a\\b) = %q, want empty", got)
	}
}

func TestLocalCopyIfMatchAndMoveSamePath(t *testing.T) {
	ctx := context.Background()
	reg := New()
	reg.RegisterDriver("local", LocalDriver(Root(t.TempDir())))
	reg.Disk("local", Use("local"))
	d, err := reg.Of("local")
	if err != nil {
		t.Fatalf("Of: %v", err)
	}

	if err := d.PutString(ctx, "a.txt", "hello"); err != nil {
		t.Fatalf("put: %v", err)
	}
	info, err := d.Info(ctx, "a.txt")
	if err != nil {
		t.Fatalf("info: %v", err)
	}
	if info.ETag == "" {
		t.Fatal("expected non-empty ETag on local driver")
	}
	if err := d.Copy(ctx, "a.txt", "b.txt", CopyIfMatch("wrong-etag")); err == nil {
		t.Fatal("expected CopyIfMatch mismatch error")
	}
	if err := d.Copy(ctx, "a.txt", "b.txt", CopyIfMatch(info.ETag)); err != nil {
		t.Fatalf("CopyIfMatch matching etag failed: %v", err)
	}
	if err := d.Move(ctx, "a.txt", "a.txt"); err != nil {
		t.Fatalf("Move(same, same) failed: %v", err)
	}
	got, err := d.GetString(ctx, "a.txt")
	if err != nil || got != "hello" {
		t.Fatalf("Move(same, same) corrupted or deleted file: got=%q err=%v", got, err)
	}
}
