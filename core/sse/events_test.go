package sse_test

import (
	"errors"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/duxweb/runa/core"
	"github.com/duxweb/runa/core/sse"
)

func TestEventsMultilineAndHeartbeats(t *testing.T) {
	input := "\xef\xbb\xbf: beat\r\n\r\nevent: update\rdata: one\rdata:  two\r\rdata:"
	var frames []sse.Event
	for frame, err := range sse.Events(iotest.OneByteReader(strings.NewReader(input)), 64) {
		if err != nil {
			t.Fatal(err)
		}
		frames = append(frames, frame)
	}
	if len(frames) != 3 || frames[0].Data != nil || string(frames[0].Raw) != ": beat\n\n" || frames[1].Name != "update" || string(frames[1].Data) != "one\n two" || frames[2].Data == nil || len(frames[2].Data) > 0 {
		t.Fatalf("frames: %+v", frames)
	}
}

func TestEventsBoundWholeFrame(t *testing.T) {
	for _, in := range []string{"data: abc", "data: abc\n\n", "data: a\ndata: b\n\n"} {
		for _, delta := range []int{-1, 0} {
			count := 0
			for _, err := range sse.Events(strings.NewReader(in), len(in)+delta) {
				count++
				if delta == 0 && err != nil || delta < 0 && !errors.Is(err, core.ErrTooLarge) {
					t.Fatalf("input=%q delta=%d err=%v", in, delta, err)
				}
			}
			if count != 1 {
				t.Fatalf("events=%d", count)
			}
		}
	}
}
