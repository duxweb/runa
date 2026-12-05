package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/cloudwego/eino/components/embedding"
)

type checkedEmbedder struct{ embedding.Embedder }

func (embedder checkedEmbedder) EmbedStrings(ctx context.Context, texts []string, options ...embedding.Option) ([][]float64, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	values, err := embedder.Embedder.EmbedStrings(ctx, texts, options...)
	if err != nil {
		return nil, err
	}
	if len(values) != len(texts) {
		return nil, fmt.Errorf("openai embedding: got %d vectors for %d inputs", len(values), len(texts))
	}
	for _, value := range values {
		if len(value) == 0 {
			return nil, errors.New("openai embedding: response contains an empty vector")
		}
	}
	return values, nil
}

// Eino's embedding component preserves response order; compatible providers may
// return indexed vectors out of order, so normalize the transport response.
type orderedEmbeddingTransport struct{ base http.RoundTripper }

func (transport orderedEmbeddingTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := transport.base.RoundTrip(request)
	if err != nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		return response, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (64<<20)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > 64<<20 {
		return nil, errors.New("openai embedding: response exceeds 64 MiB")
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		return nil, err
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(body["data"], &rows); err != nil {
		return nil, err
	}
	ordered := make([]json.RawMessage, len(rows))
	for _, row := range rows {
		var entry struct{ Index int }
		if err := json.Unmarshal(row, &entry); err != nil {
			return nil, err
		}
		if entry.Index < 0 || entry.Index >= len(rows) || ordered[entry.Index] != nil {
			return nil, errors.New("openai embedding: invalid response vector indices")
		}
		ordered[entry.Index] = row
	}
	body["data"], err = json.Marshal(ordered)
	if err != nil {
		return nil, err
	}
	data, err = json.Marshal(body)
	if err != nil {
		return nil, err
	}
	response.Body = io.NopCloser(bytes.NewReader(data))
	response.ContentLength = int64(len(data))
	response.Header.Set("Content-Length", strconv.Itoa(len(data)))
	response.TransferEncoding = nil
	return response, nil
}
