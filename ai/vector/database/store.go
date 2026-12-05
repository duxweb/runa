package database

import (
	"container/heap"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/duxweb/runa/ai/vector"
	"github.com/pgvector/pgvector-go"
)

type Dialect string

const (
	SQLite   Dialect = "sqlite"
	MySQL    Dialect = "mysql"
	Postgres Dialect = "postgres"
)

var (
	ErrUnsupportedDialect = errors.New("vector database: unsupported SQL dialect")
	tablePrefixPattern    = regexp.MustCompile(`^[a-zA-Z0-9_]{0,20}$`)
)

// Store implements vector storage with pgvector or portable BLOB vectors.
type Store struct {
	DB          *sql.DB
	Dialect     Dialect
	HNSW        bool
	TablePrefix string
}

var _ vector.Store = (*Store)(nil)

func (store *Store) validate() error {
	if store == nil || store.DB == nil {
		return errors.New("vector database: SQL database is required")
	}
	if !tablePrefixPattern.MatchString(store.TablePrefix) {
		return fmt.Errorf("vector database: invalid table prefix %q", store.TablePrefix)
	}
	switch store.Dialect {
	case SQLite, MySQL, Postgres:
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedDialect, store.Dialect)
	}
}

func (store *Store) CreateCollection(ctx context.Context, name string, dimension int) error {
	if err := store.validate(); err != nil {
		return err
	}
	if name == "" || dimension < 1 || dimension > 16000 {
		return vector.ErrInvalidCollection
	}
	if err := store.ensureCatalog(ctx); err != nil {
		return err
	}
	if err := store.registerCollection(ctx, name, dimension); err != nil {
		return err
	}
	table := store.collectionTable(name)
	if store.Dialect == Postgres {
		if _, err := store.DB.ExecContext(ctx, "CREATE EXTENSION IF NOT EXISTS vector"); err != nil {
			return fmt.Errorf("vector database: could not enable pgvector; run `CREATE EXTENSION vector;` with a privileged database user: %w", err)
		}
		query := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id VARCHAR(191) PRIMARY KEY, dimension INTEGER NOT NULL, content TEXT NOT NULL, metadata JSONB NOT NULL, embedding vector(%d) NOT NULL)", table, dimension)
		if _, err := store.DB.ExecContext(ctx, query); err != nil {
			return err
		}
		if store.HNSW {
			index := store.collectionIndex(name)
			query = fmt.Sprintf("CREATE INDEX IF NOT EXISTS %s ON %s USING hnsw (embedding vector_cosine_ops)", index, table)
			_, err := store.DB.ExecContext(ctx, query)
			return err
		}
		return nil
	}
	vectorType, metadataType := "BLOB", "TEXT"
	if store.Dialect == MySQL {
		vectorType, metadataType = "LONGBLOB", "JSON"
	}
	query := fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (id VARCHAR(191) PRIMARY KEY, dimension INTEGER NOT NULL, content TEXT NOT NULL, metadata %s NOT NULL, embedding %s NOT NULL)", table, metadataType, vectorType)
	_, err := store.DB.ExecContext(ctx, query)
	return err
}

func (store *Store) DeleteCollection(ctx context.Context, name string) error {
	if err := store.validate(); err != nil {
		return err
	}
	if name == "" {
		return vector.ErrInvalidCollection
	}
	if err := store.ensureCatalog(ctx); err != nil {
		return err
	}
	if _, err := store.DB.ExecContext(ctx, "DROP TABLE IF EXISTS "+store.collectionTable(name)); err != nil {
		return err
	}
	_, err := store.DB.ExecContext(ctx, "DELETE FROM "+store.catalogTable()+" WHERE collection_id = "+store.placeholder(1), collectionTable(name))
	return err
}

func (store *Store) Upsert(ctx context.Context, name string, points []vector.Point) error {
	if err := store.validate(); err != nil {
		return err
	}
	if name == "" {
		return vector.ErrInvalidCollection
	}
	dimension, exists, err := store.collectionDimension(ctx, name)
	if err != nil {
		return err
	}
	if !exists {
		return vector.ErrInvalidCollection
	}
	if len(points) > 0 && dimension != len(points[0].Vector) {
		return vector.ErrDimensionMismatch
	}
	table := store.collectionTable(name)
	for _, point := range points {
		if err := validateVector(point.Vector); err != nil {
			return err
		}
	}
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, point := range points {
		if point.ID == "" || len(point.Vector) == 0 {
			return fmt.Errorf("vector database: point id and vector are required")
		}
		if len(point.Vector) != dimension {
			return vector.ErrDimensionMismatch
		}
		metadata, err := json.Marshal(point.Metadata)
		if err != nil {
			return err
		}
		var embedding any
		if store.Dialect == Postgres {
			embedding = pgvector.NewVector(point.Vector)
		} else {
			embedding = encodeVector(point.Vector)
		}
		query := fmt.Sprintf("INSERT INTO %s (id, dimension, content, metadata, embedding) VALUES (%s, %s, %s, %s, %s)", table, store.placeholder(1), store.placeholder(2), store.placeholder(3), store.placeholder(4), store.placeholder(5))
		switch store.Dialect {
		case Postgres, SQLite:
			query += " ON CONFLICT (id) DO UPDATE SET dimension = excluded.dimension, content = excluded.content, metadata = excluded.metadata, embedding = excluded.embedding"
		case MySQL:
			query += " ON DUPLICATE KEY UPDATE dimension = VALUES(dimension), content = VALUES(content), metadata = VALUES(metadata), embedding = VALUES(embedding)"
		}
		if _, err := tx.ExecContext(ctx, query, point.ID, len(point.Vector), point.Text, string(metadata), embedding); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (store *Store) Delete(ctx context.Context, name string, ids []string) error {
	if err := store.validate(); err != nil {
		return err
	}
	if name == "" {
		return vector.ErrInvalidCollection
	}
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if id == "" {
			return fmt.Errorf("vector database: point id is required")
		}
	}
	table := store.collectionTable(name)
	tx, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	const batchSize = 500
	for start := 0; start < len(ids); start += batchSize {
		chunk := ids[start:min(start+batchSize, len(ids))]
		arguments := make([]any, len(chunk))
		placeholders := make([]string, len(chunk))
		for index, id := range chunk {
			arguments[index] = id
			placeholders[index] = store.placeholder(index + 1)
		}
		query := "DELETE FROM " + table + " WHERE id IN (" + strings.Join(placeholders, ", ") + ")"
		if _, err := tx.ExecContext(ctx, query, arguments...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (store *Store) Search(ctx context.Context, name string, queryVector []float32, limit int) ([]vector.Result, error) {
	if err := store.validate(); err != nil {
		return nil, err
	}
	if err := validateVector(queryVector); err != nil {
		return nil, err
	}
	if name == "" || len(queryVector) == 0 {
		return nil, vector.ErrInvalidCollection
	}
	dimension, exists, err := store.collectionDimension(ctx, name)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, vector.ErrInvalidCollection
	}
	if dimension != len(queryVector) {
		return nil, vector.ErrDimensionMismatch
	}
	if limit < 1 {
		limit = 10
	}
	if limit > 1000 {
		limit = 1000
	}
	table := store.collectionTable(name)
	if store.Dialect == Postgres {
		query := fmt.Sprintf("SELECT id, dimension, content, metadata, 1 - (embedding <=> %s) AS score FROM %s WHERE dimension = %s ORDER BY embedding <=> %s LIMIT %s", store.placeholder(1), table, store.placeholder(2), store.placeholder(1), store.placeholder(3))
		rows, err := store.DB.QueryContext(ctx, query, pgvector.NewVector(queryVector), len(queryVector), limit)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		return scanResults(rows)
	}
	rows, err := store.DB.QueryContext(ctx, "SELECT id, dimension, content, metadata, embedding FROM "+table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	top := make(resultMinHeap, 0, limit)
	for rows.Next() {
		var id, content string
		var dimension int
		var metadata, encoded []byte
		if err := rows.Scan(&id, &dimension, &content, &metadata, &encoded); err != nil {
			return nil, err
		}
		if dimension != len(queryVector) {
			return nil, vector.ErrDimensionMismatch
		}
		values, err := decodeVector(encoded, dimension)
		if err != nil {
			return nil, err
		}
		score := cosine(queryVector, values)
		if len(top) == limit && !betterResult(score, id, top[0]) {
			continue
		}
		var fields map[string]any
		if len(metadata) > 0 {
			if err := json.Unmarshal(metadata, &fields); err != nil {
				return nil, err
			}
		}
		candidate := vector.Result{
			Point: vector.Point{ID: id, Vector: values, Text: content, Metadata: fields},
			Score: score,
		}
		if len(top) < limit {
			heap.Push(&top, candidate)
		} else {
			top[0] = candidate
			heap.Fix(&top, 0)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	results := []vector.Result(top)
	sortResults(results)
	return results, nil
}

func (store *Store) placeholder(index int) string {
	if store.Dialect == Postgres {
		return fmt.Sprintf("$%d", index)
	}
	return "?"
}

func (store *Store) ensureCatalog(ctx context.Context) error {
	_, err := store.DB.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS "+store.catalogTable()+" (collection_id VARCHAR(64) PRIMARY KEY, dimension INTEGER NOT NULL)")
	return err
}

func (store *Store) registerCollection(ctx context.Context, name string, dimension int) error {
	id := collectionTable(name)
	catalog := store.catalogTable()
	query := "INSERT INTO " + catalog + " (collection_id, dimension) VALUES (" + store.placeholder(1) + ", " + store.placeholder(2) + ")"
	switch store.Dialect {
	case Postgres, SQLite:
		query += " ON CONFLICT (collection_id) DO NOTHING"
	case MySQL:
		query = "INSERT IGNORE INTO " + catalog + " (collection_id, dimension) VALUES (?, ?)"
	}
	if _, err := store.DB.ExecContext(ctx, query, id, dimension); err != nil {
		return err
	}
	storedDimension, exists, err := store.collectionDimension(ctx, name)
	if err != nil {
		return err
	}
	if !exists || storedDimension != dimension {
		return vector.ErrDimensionMismatch
	}
	return nil
}

func (store *Store) collectionDimension(ctx context.Context, name string) (int, bool, error) {
	var dimension int
	err := store.DB.QueryRowContext(ctx, "SELECT dimension FROM "+store.catalogTable()+" WHERE collection_id = "+store.placeholder(1), collectionTable(name)).Scan(&dimension)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return dimension, err == nil, err
}

func (store *Store) catalogTable() string {
	return store.TablePrefix + "runa_ai_vector_collections"
}

func (store *Store) collectionTable(name string) string {
	return store.TablePrefix + collectionTable(name)
}

func (store *Store) collectionIndex(name string) string {
	return store.TablePrefix + collectionIndex(name)
}

func collectionTable(name string) string {
	checksum := sha256.Sum256([]byte(name))
	return "runa_ai_vectors_" + hex.EncodeToString(checksum[:12])
}

func collectionIndex(name string) string {
	checksum := sha256.Sum256([]byte(name))
	return "runa_ai_hnsw_" + hex.EncodeToString(checksum[:12])
}

func encodeVector(values []float32) []byte {
	encoded := make([]byte, len(values)*4)
	for index, value := range values {
		bits := math.Float32bits(value)
		encoded[index*4] = byte(bits)
		encoded[index*4+1] = byte(bits >> 8)
		encoded[index*4+2] = byte(bits >> 16)
		encoded[index*4+3] = byte(bits >> 24)
	}
	return encoded
}

func decodeVector(encoded []byte, dimension int) ([]float32, error) {
	if len(encoded) != dimension*4 {
		return nil, vector.ErrDimensionMismatch
	}
	values := make([]float32, dimension)
	for index := range values {
		bits := uint32(encoded[index*4]) | uint32(encoded[index*4+1])<<8 | uint32(encoded[index*4+2])<<16 | uint32(encoded[index*4+3])<<24
		values[index] = math.Float32frombits(bits)
	}
	return values, nil
}

func cosine(left, right []float32) float64 {
	var dot, leftNorm, rightNorm float64
	for index := range left {
		dot += float64(left[index]) * float64(right[index])
		leftNorm += float64(left[index]) * float64(left[index])
		rightNorm += float64(right[index]) * float64(right[index])
	}
	if leftNorm == 0 || rightNorm == 0 {
		return 0
	}
	return dot / (math.Sqrt(leftNorm) * math.Sqrt(rightNorm))
}

func sortResults(results []vector.Result) {
	sort.Slice(results, func(left, right int) bool {
		if results[left].Score == results[right].Score {
			return results[left].ID < results[right].ID
		}
		return results[left].Score > results[right].Score
	})
}

func betterResult(score float64, id string, current vector.Result) bool {
	if score == current.Score {
		return id < current.ID
	}
	return score > current.Score
}

type resultMinHeap []vector.Result

func (h resultMinHeap) Len() int { return len(h) }
func (h resultMinHeap) Less(i, j int) bool {
	if h[i].Score == h[j].Score {
		return h[i].ID > h[j].ID
	}
	return h[i].Score < h[j].Score
}
func (h resultMinHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *resultMinHeap) Push(x any)   { *h = append(*h, x.(vector.Result)) }
func (h *resultMinHeap) Pop() any {
	old := *h
	item := old[len(old)-1]
	*h = old[:len(old)-1]
	return item
}

type rowScanner interface {
	Next() bool
	Scan(...any) error
	Err() error
}

func scanResults(rows rowScanner) ([]vector.Result, error) {
	results := make([]vector.Result, 0)
	for rows.Next() {
		var id, content string
		var dimension int
		var metadata []byte
		var score float64
		if err := rows.Scan(&id, &dimension, &content, &metadata, &score); err != nil {
			return nil, err
		}
		var fields map[string]any
		if err := json.Unmarshal(metadata, &fields); err != nil {
			return nil, err
		}
		results = append(results, vector.Result{Point: vector.Point{ID: id, Metadata: fields, Text: content}, Score: score})
	}
	return results, rows.Err()
}

func validateVector(values []float32) error {
	if len(values) == 0 {
		return vector.ErrDimensionMismatch
	}
	for _, value := range values {
		if math.IsNaN(float64(value)) || math.IsInf(float64(value), 0) {
			return errors.New("vector database: vector components must be finite")
		}
	}
	return nil
}
