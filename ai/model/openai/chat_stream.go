package openai

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/duxweb/runa/core"
)

// The SDK maps both [DONE] and a socket EOF to io.EOF. Check the response
// before that distinction is lost, while keeping its native model and options.
type chatStreamTransport struct{ base http.RoundTripper }

func (t chatStreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := t.base.RoundTrip(req)
	if err != nil || res.StatusCode < 200 || res.StatusCode >= 300 ||
		req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/chat/completions") ||
		req.Header.Get("Accept") != "text/event-stream" {
		return res, err
	}
	mediaType, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "text/event-stream", "", "text/plain": // Some gateways omit the type or sniff the first line.
		res.Body = &checkedChatBody{ReadCloser: res.Body}
	}
	return res, nil
}

const maxChatLine = 4 << 20

// The SDK consumes individual data lines, including feeds without blank
// separators. Forward each Read immediately and retain only a split line.
type checkedChatBody struct {
	io.ReadCloser
	partial  []byte
	terminal bool
	finalLF  bool
}

func (b *checkedChatBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if b.finalLF {
		b.finalLF = false
		p[0] = '\n'
		return 1, io.EOF
	}
	n, err := b.ReadCloser.Read(p)
	for data := p[:n]; len(data) > 0; {
		line, rest, complete := bytes.Cut(data, []byte{'\n'})
		if len(b.partial)+len(line) > maxChatLine {
			return n - len(data), core.ErrTooLarge
		}
		if !complete {
			b.partial = append(b.partial, line...)
			break
		}
		if len(b.partial) > 0 {
			line = append(b.partial, line...)
			b.partial = line[:0]
			if cap(b.partial) > 64<<10 {
				b.partial = nil // Release large tool payloads before the next chunk.
			}
		}
		b.observe(line)
		data = rest
	}
	if err == io.EOF {
		if len(b.partial) > 0 {
			b.observe(b.partial)
			b.partial = nil
			// ReadBytes in the SDK drops the final line without a newline.
			if b.terminal {
				if n == len(p) {
					b.finalLF = true
					return n, nil
				}
				p[n] = '\n'
				n++
			}
		}
		if !b.terminal {
			return n, io.ErrUnexpectedEOF
		}
	}
	return n, err
}

func (b *checkedChatBody) observe(line []byte) {
	if b.terminal {
		return
	}
	raw, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:"))
	if !ok {
		return
	}
	raw = bytes.TrimSpace(raw)
	if bytes.Equal(raw, []byte("[DONE]")) {
		b.terminal = true
		return
	}
	// Avoid decoding ordinary deltas. Only an actual choice field can finish
	// a turn, never text inside a message, a comment or a tool argument.
	_, value, found := bytes.Cut(raw, []byte(`"finish_reason"`))
	if !found || !bytes.HasPrefix(bytes.TrimLeft(value, ": \t"), []byte{'"'}) {
		return
	}
	var frame struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
		}
	}
	if json.Unmarshal(raw, &frame) != nil || len(frame.Choices) == 0 {
		return
	}
	reason := strings.TrimSpace(frame.Choices[0].FinishReason)
	b.terminal = reason != "" && reason != "null"
}
