package rag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/embedding"
	"github.com/duxweb/runa/ai"
	"github.com/duxweb/runa/ai/vector"
)

var ErrInvalidInput = errors.New("rag: invalid input")

// Parser extracts searchable text from one source file.
type Parser interface {
	Parse(context.Context, string, []byte) (string, error)
}

// ParserRegistry selects parsers by lower-cased file extension.
type ParserRegistry struct {
	mu      sync.RWMutex
	parsers map[string]Parser
}

func NewParserRegistry() *ParserRegistry {
	return &ParserRegistry{parsers: make(map[string]Parser)}
}

func (registry *ParserRegistry) Register(extension string, parser Parser) error {
	extension = strings.ToLower(strings.TrimPrefix(extension, "."))
	if registry == nil || extension == "" || parser == nil {
		return ErrInvalidInput
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if _, exists := registry.parsers[extension]; exists {
		return fmt.Errorf("rag: parser for .%s is already registered", extension)
	}
	registry.parsers[extension] = parser
	return nil
}

// Replace deliberately overrides a parser, for example to configure PDF or OCR.
func (registry *ParserRegistry) Replace(extension string, parser Parser) error {
	extension = strings.ToLower(strings.TrimPrefix(extension, "."))
	if registry == nil || extension == "" || parser == nil {
		return ErrInvalidInput
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.parsers[extension] = parser
	return nil
}

func (registry *ParserRegistry) Parse(ctx context.Context, filename string, data []byte) (string, error) {
	if registry == nil {
		return "", ErrInvalidInput
	}
	extension := strings.TrimPrefix(strings.ToLower(filepath.Ext(filename)), ".")
	registry.mu.RLock()
	parser := registry.parsers[extension]
	registry.mu.RUnlock()
	if parser == nil {
		return "", fmt.Errorf("rag: no parser registered for .%s", extension)
	}
	return parser.Parse(ctx, filename, data)
}

// ChunkOptions bounds the character length and repeated overlap of text chunks.
type ChunkOptions struct {
	MaxChars int
	Overlap  int
}

// Chunk splits text on rune boundaries and prefers whitespace boundaries.
func Chunk(text string, options ChunkOptions) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if options.MaxChars < 1 {
		options.MaxChars = 1200
	}
	if options.Overlap < 0 {
		options.Overlap = 0
	}
	if options.Overlap > options.MaxChars/2 {
		options.Overlap = options.MaxChars / 2
	}
	runes := []rune(text)
	chunks := make([]string, 0, (len(runes)+options.MaxChars-1)/options.MaxChars)
	for start := 0; start < len(runes); {
		end := min(start+options.MaxChars, len(runes))
		if end < len(runes) {
			boundary := end
			minimum := start + options.MaxChars/2
			for boundary > minimum && !isBoundary(runes[boundary-1]) {
				boundary--
			}
			if boundary > minimum {
				end = boundary
			}
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			chunks = append(chunks, chunk)
		}
		if end == len(runes) {
			break
		}
		next := end - options.Overlap
		if next <= start {
			next = end
		}
		start = next
	}
	return chunks
}

func isBoundary(value rune) bool {
	return value == '\n' || value == '\r' || value == ' ' || value == '\t'
}

// Service parses, chunks, embeds, and indexes source documents.
type Service struct {
	Parsers   *ParserRegistry
	Embedder  embedding.Embedder
	Vectors   vector.Store
	ChunkSize int
	Overlap   int
	BatchSize int
}

// Ingest stores one document under its knowledge-base collection.
func (service *Service) Ingest(ctx context.Context, collection, documentID, filename string, data []byte) (int, error) {
	if service == nil || service.Parsers == nil || service.Embedder == nil || service.Vectors == nil || collection == "" || documentID == "" || len(data) == 0 {
		return 0, ErrInvalidInput
	}
	content, err := service.Parsers.Parse(ctx, filename, data)
	if err != nil {
		return 0, err
	}
	return service.IngestText(ctx, collection, documentID, filename, content)
}

// IngestText chunks, embeds, and indexes pre-extracted document text.
func (service *Service) IngestText(ctx context.Context, collection, documentID, filename, content string) (int, error) {
	if service == nil || service.Embedder == nil || service.Vectors == nil || collection == "" || documentID == "" {
		return 0, ErrInvalidInput
	}
	chunks := Chunk(content, ChunkOptions{MaxChars: service.ChunkSize, Overlap: service.Overlap})
	if len(chunks) == 0 {
		return 0, fmt.Errorf("rag: document contains no searchable text")
	}
	if len(chunks) > 10000 {
		return 0, fmt.Errorf("rag: document exceeds the limit of 10000 chunks")
	}
	batchSize := service.BatchSize
	if batchSize < 1 || batchSize > 128 {
		batchSize = 32
	}
	embeddings := make([][]float64, 0, len(chunks))
	for start := 0; start < len(chunks); start += batchSize {
		end := min(start+batchSize, len(chunks))
		batch, err := service.Embedder.EmbedStrings(ctx, chunks[start:end], ai.WithEmbeddingTask(ai.EmbeddingTaskDocument))
		if err != nil {
			return 0, err
		}
		if len(batch) != end-start {
			return 0, fmt.Errorf("rag: embedding provider returned %d vectors for %d chunks", len(batch), end-start)
		}
		embeddings = append(embeddings, batch...)
	}
	if len(embeddings) != len(chunks) || len(embeddings) == 0 || len(embeddings[0]) == 0 {
		return 0, fmt.Errorf("rag: embedding provider returned %d vectors for %d chunks", len(embeddings), len(chunks))
	}
	dimension := len(embeddings[0])
	points := make([]vector.Point, len(chunks))
	for index, values := range embeddings {
		if len(values) != dimension {
			return 0, vector.ErrDimensionMismatch
		}
		vectorValues := make([]float32, len(values))
		for component, value := range values {
			vectorValues[component] = float32(value)
		}
		points[index] = vector.Point{
			ID:       pointID(collection, documentID, index),
			Vector:   vectorValues,
			Text:     chunks[index],
			Metadata: map[string]any{"document_id": documentID, "chunk_index": index, "filename": filename},
		}
	}
	if err := service.Vectors.CreateCollection(ctx, collection, dimension); err != nil {
		return 0, err
	}
	if err := service.Vectors.Upsert(ctx, collection, points); err != nil {
		return 0, err
	}
	return len(points), nil
}

// DeleteDocument removes the indexed chunks created by Ingest.
func (service *Service) DeleteDocument(ctx context.Context, collection, documentID string, chunkCount int) error {
	if service == nil || service.Vectors == nil || collection == "" || documentID == "" || chunkCount < 0 {
		return ErrInvalidInput
	}
	ids := make([]string, chunkCount)
	for index := range ids {
		ids[index] = pointID(collection, documentID, index)
	}
	for start := 0; start < len(ids); start += 500 {
		if err := service.Vectors.Delete(ctx, collection, ids[start:min(start+500, len(ids))]); err != nil {
			return err
		}
	}
	return nil
}

// Search embeds a query and retrieves its nearest document chunks.
func (service *Service) Search(ctx context.Context, collection, query string, limit int) ([]vector.Result, error) {
	if service == nil || service.Embedder == nil || service.Vectors == nil || collection == "" || strings.TrimSpace(query) == "" {
		return nil, ErrInvalidInput
	}
	embeddings, err := service.Embedder.EmbedStrings(ctx, []string{query}, ai.WithEmbeddingTask(ai.EmbeddingTaskQuery))
	if err != nil {
		return nil, err
	}
	if len(embeddings) != 1 || len(embeddings[0]) == 0 {
		return nil, fmt.Errorf("rag: embedding provider returned an invalid query vector")
	}
	values := make([]float32, len(embeddings[0]))
	for index, value := range embeddings[0] {
		values[index] = float32(value)
	}
	return service.Vectors.Search(ctx, collection, values, limit)
}

func pointID(collection, documentID string, index int) string {
	checksum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", collection, documentID, index)))
	return hex.EncodeToString(checksum[:])
}
