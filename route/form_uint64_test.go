package route_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/duxweb/runa/route"
)

func TestFormUint64(t *testing.T) {
	for raw, want := range map[string]route.FormUint64{`{}`: 7, `{"id":null}`: 0, `{"id":""}`: 0, `{"id":"  "}`: 0, `{"id":0}`: 0, `{"id":" 0012 "}`: 12, `{"id":18446744073709551615}`: math.MaxUint64} {
		dst := struct {
			ID route.FormUint64 `json:"id"`
		}{7}
		if err := json.Unmarshal([]byte(raw), &dst); err != nil || dst.ID != want {
			t.Errorf("%s: got %d err=%v", raw, dst.ID, err)
		}
	}
	for _, raw := range []string{`-1`, `0.1`, `1e3`, `true`, `"18446744073709551616"`, `"null"`, `"0x1"`, `[]`} {
		id := route.FormUint64(7)
		if err := json.Unmarshal([]byte(raw), &id); err == nil || id != 7 {
			t.Errorf("%s: got %d err=%v", raw, id, err)
		}
	}
}
