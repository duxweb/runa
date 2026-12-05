package session

import (
	"context"
	"errors"
	"time"

	"github.com/cloudwego/eino/schema"
)

var (
	ErrNotFound = errors.New("ai session: not found")
	ErrConflict = errors.New("ai session: already exists")
)

// Session stores ownership and the model selected for a conversation.
type Session struct {
	ID          string    `json:"id"`
	OwnerID     string    `json:"owner_id"`
	Title       string    `json:"title"`
	Model       string    `json:"model"`
	AssistantID string    `json:"assistant_id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Message stores one native Eino message in conversation order.
type Message struct {
	Sequence  uint64
	Value     *schema.Message
	CreatedAt time.Time
}

// Store persists sessions and their Eino message history.
type Store interface {
	Create(context.Context, Session) error
	Get(context.Context, string, string) (Session, error)
	List(context.Context, string) ([]Session, error)
	SetModel(context.Context, string, string, string) error
	Append(context.Context, string, string, *schema.Message) error
	History(context.Context, string, string) ([]Message, error)
}

// CheckpointStore persists serialized Eino agent checkpoints.
type CheckpointStore interface {
	Get(context.Context, string) ([]byte, bool, error)
	Set(context.Context, string, []byte) error
}

// CheckpointDeleter optionally removes completed or expired checkpoints.
type CheckpointDeleter interface {
	Delete(context.Context, string) error
}
