package session

import (
	"context"
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
)

// MemoryStore is an in-process Store for tests and single-process development.
type MemoryStore struct {
	mu       sync.RWMutex
	sessions map[string]Session
	messages map[string][]Message
}

// NewMemoryStore creates an empty Store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{sessions: make(map[string]Session), messages: make(map[string][]Message)}
}

func (store *MemoryStore) Create(ctx context.Context, session Session) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if session.ID == "" || session.OwnerID == "" {
		return ErrNotFound
	}
	if session.CreatedAt.IsZero() {
		session.CreatedAt = time.Now().UTC()
	}
	if session.UpdatedAt.IsZero() {
		session.UpdatedAt = session.CreatedAt
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.sessions[session.ID]; exists {
		return ErrConflict
	}
	store.sessions[session.ID] = session
	return nil
}

func (store *MemoryStore) Get(ctx context.Context, ownerID, id string) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	store.mu.RLock()
	value, exists := store.sessions[id]
	store.mu.RUnlock()
	if !exists || value.OwnerID != ownerID {
		return Session{}, ErrNotFound
	}
	return value, nil
}

func (store *MemoryStore) List(ctx context.Context, ownerID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	store.mu.RLock()
	result := make([]Session, 0)
	for _, value := range store.sessions {
		if value.OwnerID == ownerID {
			result = append(result, value)
		}
	}
	store.mu.RUnlock()
	sort.Slice(result, func(i, j int) bool { return result[i].UpdatedAt.After(result[j].UpdatedAt) })
	return result, nil
}

func (store *MemoryStore) SetModel(ctx context.Context, ownerID, id, modelName string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	value, exists := store.sessions[id]
	if !exists || value.OwnerID != ownerID {
		return ErrNotFound
	}
	value.Model = modelName
	value.UpdatedAt = time.Now().UTC()
	store.sessions[id] = value
	return nil
}

func (store *MemoryStore) Append(ctx context.Context, ownerID, id string, value *schema.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if value == nil {
		return ErrNotFound
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	var copied schema.Message
	if err := json.Unmarshal(encoded, &copied); err != nil {
		return err
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	session, exists := store.sessions[id]
	if !exists || session.OwnerID != ownerID {
		return ErrNotFound
	}
	items := store.messages[id]
	items = append(items, Message{Sequence: uint64(len(items) + 1), Value: &copied, CreatedAt: time.Now().UTC()})
	store.messages[id] = items
	session.UpdatedAt = time.Now().UTC()
	store.sessions[id] = session
	return nil
}

func (store *MemoryStore) History(ctx context.Context, ownerID, id string) ([]Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := store.Get(ctx, ownerID, id); err != nil {
		return nil, err
	}
	store.mu.RLock()
	items := append([]Message(nil), store.messages[id]...)
	store.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Sequence < items[j].Sequence })
	for index := range items {
		encoded, err := json.Marshal(items[index].Value)
		if err != nil {
			return nil, err
		}
		var copied schema.Message
		if err := json.Unmarshal(encoded, &copied); err != nil {
			return nil, err
		}
		items[index].Value = &copied
	}
	return items, nil
}

// MemoryCheckpoints stores serialized checkpoints in process memory.
type MemoryCheckpoints struct {
	mu    sync.RWMutex
	items map[string][]byte
}

var _ CheckpointStore = (*MemoryCheckpoints)(nil)
var _ CheckpointDeleter = (*MemoryCheckpoints)(nil)

// NewMemoryCheckpoints creates an empty in-memory checkpoint store.
func NewMemoryCheckpoints() *MemoryCheckpoints {
	return &MemoryCheckpoints{items: make(map[string][]byte)}
}

func (store *MemoryCheckpoints) Get(ctx context.Context, id string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	store.mu.RLock()
	value, exists := store.items[id]
	store.mu.RUnlock()
	return append([]byte(nil), value...), exists, nil
}

func (store *MemoryCheckpoints) Set(ctx context.Context, id string, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id == "" {
		return ErrNotFound
	}
	store.mu.Lock()
	store.items[id] = append([]byte(nil), value...)
	store.mu.Unlock()
	return nil
}

func (store *MemoryCheckpoints) Delete(ctx context.Context, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mu.Lock()
	delete(store.items, id)
	store.mu.Unlock()
	return nil
}
