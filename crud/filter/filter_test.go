package filter

import (
	"reflect"
	"testing"
	"time"
)

func TestFilterBuilders(t *testing.T) {
	eq := Eq[int]("status").Field("state")
	if eq.Name != "status" || eq.Target != "state" || eq.Operator != EqOp {
		t.Fatalf("eq = %#v", eq)
	}
	like := Like("name")
	if like.Target != "name" || like.Operator != LikeOp {
		t.Fatalf("like = %#v", like)
	}
	in := In[string]("role")
	if in.Operator != InOp {
		t.Fatalf("in = %#v", in)
	}
	between := Between[int]("price")
	if between.Operator != BetweenOp {
		t.Fatalf("between = %#v", between)
	}
	search := Search("keyword", "title", "body")
	if search.Operator != SearchOp || len(search.Meta["fields"].([]string)) != 2 {
		t.Fatalf("search = %#v", search)
	}
	sw := Switch[int]("status", map[int]int{1: 2})
	if sw.Operator != SwitchOp || sw.Meta["values"] == nil {
		t.Fatalf("switch = %#v", sw)
	}
}

func TestFilterParseTypesAndInvalidValues(t *testing.T) {
	if got, ok := Eq[uint]("id").ParseOK("42"); !ok || got.Value != uint(42) {
		t.Fatalf("uint eq = %#v ok=%v", got, ok)
	}
	if got, ok := Eq[uint64]("big").ParseOK("9007199254740993"); !ok || got.Value != uint64(9007199254740993) {
		t.Fatalf("uint64 eq = %#v ok=%v", got, ok)
	}
	if got, ok := Eq[int32]("code").ParseOK("-7"); !ok || got.Value != int32(-7) {
		t.Fatalf("int32 eq = %#v ok=%v", got, ok)
	}
	wantTime := time.Date(2026, 5, 1, 10, 20, 30, 0, time.UTC)
	if got, ok := Eq[time.Time]("created_at").ParseOK("2026-05-01T10:20:30Z"); !ok || !got.Value.(time.Time).Equal(wantTime) {
		t.Fatalf("time eq = %#v ok=%v", got, ok)
	}
	if got, ok := In[uint64]("ids").ParseOK("1,bad,2"); !ok || !reflect.DeepEqual(got.Value, []any{uint64(1), uint64(2)}) {
		t.Fatalf("uint64 in = %#v ok=%v", got, ok)
	}

	// Invalid query values must NOT silently become 0.
	if got, ok := Eq[int]("status").ParseOK("abc"); ok || got.Value != nil {
		t.Fatalf("invalid int eq should fail: %#v ok=%v", got, ok)
	}
	if got := Eq[int]("status").Parse("abc"); got.Value != nil {
		t.Fatalf("Parse(abc) = %#v, want nil Value", got)
	}
	if got, ok := In[int]("ids").ParseOK("abc,def"); ok || got.Value != nil {
		t.Fatalf("all-invalid in should fail: %#v ok=%v", got, ok)
	}

	// Unmapped Switch keys must be rejected instead of passed through.
	sw := Switch[int]("visible", map[int]int{1: 2})
	if got, ok := sw.ParseOK("1"); !ok || got.Value != 2 {
		t.Fatalf("mapped switch = %#v ok=%v", got, ok)
	}
	if got, ok := sw.ParseOK("99"); ok || got.Value != nil {
		t.Fatalf("unmapped switch should fail: %#v ok=%v", got, ok)
	}
	if got := sw.Parse("99"); got.Value != nil {
		t.Fatalf("unmapped Parse(99) = %#v, want nil Value", got)
	}
}
