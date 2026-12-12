// Package sse reads bounded server-sent event frames. Terminal markers and
// application errors belong to the protocol using the stream.
package sse

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"iter"
	"math"

	"github.com/duxweb/runa/core"
)

// Event includes comment-only frames for proxies that forward heartbeats.
// Data is nil when no data field was sent. Raw uses LF line endings and
// includes the final blank line. The slices remain valid after iteration.
type Event struct {
	Name string
	Data []byte
	Raw  []byte
}

// Events yields one frame at a time, including a pending frame on clean EOF.
// maxBytes bounds each complete frame on the wire, including line endings.
// The caller owns the reader and must close it to interrupt a blocked read.
func Events(r io.Reader, maxBytes int) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		if maxBytes <= 0 || r == nil {
			yield(Event{}, errors.New("sse: reader and positive frame limit required"))
			return
		}
		scan := bufio.NewScanner(r)
		// Leave one byte for delimiter lookahead and EOF on exact fits.
		capacity := maxBytes
		if capacity < math.MaxInt {
			capacity++
		}
		scan.Buffer(make([]byte, min(capacity, 4096)), capacity)
		var split lineSplitter
		scan.Split(split.next)
		var ev Event
		size := 0
		first := true
		for scan.Scan() {
			line := scan.Bytes()
			if len(line) > maxBytes-size {
				yield(Event{}, core.ErrTooLarge)
				return
			}
			size += len(line)
			line = bytes.TrimRight(line, "\r\n")
			if first {
				first = false
				line = bytes.TrimPrefix(line, []byte("\xef\xbb\xbf"))
			}
			if len(line) == 0 {
				if len(ev.Raw) != 0 {
					ev.Raw = append(ev.Raw, '\n')
					if !yield(ev, nil) {
						return
					}
					ev = Event{}
				}
				size = 0
				continue
			}
			ev.Raw = append(ev.Raw, line...)
			ev.Raw = append(ev.Raw, '\n')
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "event":
				ev.Name = string(value)
			case "data":
				if ev.Data == nil {
					ev.Data = make([]byte, 0, len(value))
				} else {
					ev.Data = append(ev.Data, '\n')
				}
				ev.Data = append(ev.Data, value...)
			}
		}
		if err := scan.Err(); err != nil {
			if errors.Is(err, bufio.ErrTooLong) {
				err = core.ErrTooLarge
			}
			yield(Event{}, err)
			return
		}
		if len(ev.Raw) > 0 {
			ev.Raw = append(ev.Raw, '\n')
			yield(ev, nil)
		}
	}
}

// Return the delimiter with each line so the limit includes CRLF pairs.
// Remember the scanned prefix across short reads to keep line parsing linear.
type lineSplitter struct{ checked int }

func (s *lineSplitter) next(data []byte, eof bool) (int, []byte, error) {
	if offset := bytes.IndexAny(data[s.checked:], "\r\n"); offset >= 0 {
		i := s.checked + offset
		s.checked = 0
		end := i + 1
		if data[i] == '\r' {
			if end == len(data) && !eof {
				s.checked = i
				return 0, nil, nil
			}
			if end < len(data) && data[end] == '\n' {
				end++
			}
		}
		return end, data[:end], nil
	}
	s.checked = len(data)
	if eof && len(data) > 0 {
		s.checked = 0
		return len(data), data, nil
	}
	return 0, nil, nil
}
