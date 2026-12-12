package core

import (
	"errors"
	"strings"
	"testing"
)

func TestCompletePayloadLimit(t *testing.T) {
	for _, tc := range []struct {
		body  string
		limit int64
		large bool
	}{{"", 0, false}, {"a", 0, true}, {"a", 1, false}, {"ab", 1, true}, {"abc", 5, false}} {
		b, e := ReadAllLimit(strings.NewReader(tc.body), tc.limit)
		if tc.large {
			if b != nil || !errors.Is(e, ErrTooLarge) {
				t.Fatalf("overflow: %q %v", b, e)
			}
		} else if e != nil || string(b) != tc.body {
			t.Fatalf("payload: %q %v", b, e)
		}
	}
}
