package rag

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/cloudwego/eino/components/embedding"
	"github.com/duxweb/runa/ai/vector"
)

type testEmbedder struct {
	calls int
	fail  int
}

func (embedder *testEmbedder) EmbedStrings(_ context.Context, texts []string, _ ...embedding.Option) ([][]float64, error) {
	embedder.calls++
	if embedder.calls == embedder.fail {
		return nil, errors.New("embedding unavailable")
	}
	result := make([][]float64, len(texts))
	for index := range result {
		result[index] = []float64{1, 0}
	}
	return result, nil
}

type testVectors struct {
	vector.Store
	points []vector.Point
}

func (*testVectors) CreateCollection(context.Context, string, int) error { return nil }
func (store *testVectors) Upsert(_ context.Context, _ string, points []vector.Point) error {
	store.points = points
	return nil
}

func TestUnicodeChunksAndBatchedIngestDoNotPublishPartialDocuments(t *testing.T) {
	text := strings.Repeat("\u4e16\u754c hello. ", 80)
	for _, chunk := range Chunk(text, ChunkOptions{MaxChars: 24, Overlap: 4}) {
		if !utf8.ValidString(chunk) || len([]rune(chunk)) > 24 {
			t.Fatalf("invalid chunk %q", chunk)
		}
	}
	vectors := &testVectors{}
	embedder := &testEmbedder{fail: 2}
	service := &Service{Parsers: NewDefaultParserRegistry(), Embedder: embedder, Vectors: vectors, ChunkSize: 24, Overlap: 4, BatchSize: 3}
	if _, err := service.Ingest(context.Background(), "base", "document", "notes.txt", []byte(text)); err == nil || len(vectors.points) != 0 {
		t.Fatal("failed embedding published a partial document")
	}
	embedder.fail = 0
	if count, err := service.Ingest(context.Background(), "base", "document", "notes.txt", []byte(text)); err != nil || count < 4 || count != len(vectors.points) {
		t.Fatalf("ingest=%d,%v", count, err)
	}
}

func TestOfficeParserExtractsWordAndRejectsUnboundedArchives(t *testing.T) {
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	file, _ := writer.Create("word/document.xml")
	file.Write([]byte("<document><p><t>Hello</t><t>world</t></p></document>"))
	writer.Close()
	text, err := (OfficeParser{}).Parse(context.Background(), "notes.docx", data.Bytes())
	if err != nil || text != "Hello world" {
		t.Fatalf("Word text=%q,%v", text, err)
	}
	data.Reset()
	writer = zip.NewWriter(&data)
	for index := 0; index < 4097; index++ {
		writer.Create("empty")
	}
	writer.Close()
	if _, err := (OfficeParser{}).Parse(context.Background(), "notes.docx", data.Bytes()); err == nil {
		t.Fatal("unbounded Office archive was accepted")
	}

	// Verify actual decompressed byte budget enforcement (even across large compressed streams).
	var bombBuf bytes.Buffer
	bombZip := zip.NewWriter(&bombBuf)
	entry, _ := bombZip.Create("word/document.xml")
	_, _ = entry.Write([]byte("<document><p><t>"))
	chunk := bytes.Repeat([]byte{' '}, 1<<20)
	for range 33 {
		_, _ = entry.Write(chunk)
	}
	_, _ = entry.Write([]byte("</t></p></document>"))
	_ = bombZip.Close()
	if _, err := (OfficeParser{}).Parse(context.Background(), "bomb.docx", bombBuf.Bytes()); err == nil {
		t.Fatal("oversized compressed Office payload was accepted")
	}

	// Verify reader-level byte budget catches overflow even if ZIP header size is spoofed.
	var smallBuf bytes.Buffer
	smallZip := zip.NewWriter(&smallBuf)
	smallEntry, _ := smallZip.Create("word/document.xml")
	_, _ = smallEntry.Write([]byte("<document><p><t>12345678901234567890</t></p></document>"))
	_ = smallZip.Close()
	reader, err := zip.NewReader(bytes.NewReader(smallBuf.Bytes()), int64(smallBuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parseWord(reader, &zipByteBudget{remaining: 10}); err == nil {
		t.Fatal("zipByteBudget did not stop stream exceeding remaining budget")
	}
}

func TestIngestTextSkipsReparsing(t *testing.T) {
	vectors := &testVectors{}
	embedder := &testEmbedder{}
	service := &Service{Embedder: embedder, Vectors: vectors, ChunkSize: 24, Overlap: 4}
	count, err := service.IngestText(context.Background(), "base", "doc-1", "notes.txt", "hello world from pre-parsed text")
	if err != nil || count == 0 || len(vectors.points) != count {
		t.Fatalf("IngestText=%d,%v", count, err)
	}
}
