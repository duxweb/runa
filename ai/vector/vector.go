package vector

import (
	"context"
	"errors"
)

var (
	ErrInvalidCollection = errors.New("vector: invalid collection")
	ErrDimensionMismatch = errors.New("vector: dimension mismatch")
)

// Point is one indexed text segment.
type Point struct {
	ID       string         `json:"id"`
	Vector   []float32      `json:"vector"`
	Text     string         `json:"text"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// Result is a point and its normalized similarity score.
type Result struct {
	Point
	Score float64 `json:"score"`
}

// Store manages vectors grouped into independently-sized collections.
type Store interface {
	CreateCollection(context.Context, string, int) error
	DeleteCollection(context.Context, string) error
	Upsert(context.Context, string, []Point) error
	Delete(context.Context, string, []string) error
	Search(context.Context, string, []float32, int) ([]Result, error)
}
