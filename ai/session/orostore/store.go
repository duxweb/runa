package orostore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/oro"
	"github.com/duxweb/runa/ai/session"
)

type sessionRecord struct {
	oro.Model
	SessionID   string `json:"session_id"`
	OwnerID     string `json:"owner_id"`
	Title       string `json:"title"`
	ModelName   string `json:"model"`
	AssistantID string `json:"assistant_id"`
}

func (sessionRecord) Define(schema *oro.SchemaBuilder) {
	schema.Table("runa_ai_sessions")
	schema.Field("SessionID").String().Size(128).Unique()
	schema.Field("OwnerID").String().Size(128).Index()
	schema.Field("Title").String().Size(255)
	schema.Field("ModelName").Column("model").String().Size(191)
	schema.Field("AssistantID").String().Size(64).Default("")
}

type messageRecord struct {
	oro.Model
	SessionID string `json:"session_id"`
	OwnerID   string `json:"owner_id"`
	Sequence  uint64 `json:"sequence"`
	Message   string `json:"message"`
}

type checkpointRecord struct {
	CheckpointID string `json:"checkpoint_id"`
	Data         []byte `json:"data"`
}

func (checkpointRecord) Define(schema *oro.SchemaBuilder) {
	schema.Table("runa_ai_checkpoints")
	schema.Field("CheckpointID").String().Size(191).Primary()
	schema.Field("Data").Binary()
}

func (messageRecord) Define(schema *oro.SchemaBuilder) {
	schema.Table("runa_ai_session_messages")
	schema.Field("SessionID").String().Size(128).Index()
	schema.Field("OwnerID").String().Size(128).Index()
	schema.Field("Sequence").UnsignedBigInt()
	schema.Field("Message").Text()
	schema.Unique("runa_ai_session_message_order", "SessionID", "Sequence")
}

// Store persists native Eino messages with Oro.
type Store struct{ DB *oro.DB }

// Checkpoints persists Eino runner state independently of user-visible history.
type Checkpoints struct{ DB *oro.DB }

var _ session.Store = (*Store)(nil)
var _ session.CheckpointStore = (*Checkpoints)(nil)
var _ session.CheckpointDeleter = (*Checkpoints)(nil)

// Models returns the private models used by this store.
func Models() []oro.Definer {
	return []oro.Definer{sessionRecord{}, messageRecord{}, checkpointRecord{}}
}

func (store *Store) Create(ctx context.Context, value session.Session) error {
	if store == nil || store.DB == nil {
		return fmt.Errorf("ai session orostore: database is required")
	}
	if value.ID == "" || value.OwnerID == "" {
		return session.ErrNotFound
	}
	if value.CreatedAt.IsZero() {
		value.CreatedAt = time.Now().UTC()
	}
	if value.UpdatedAt.IsZero() {
		value.UpdatedAt = value.CreatedAt
	}
	_, err := store.DB.Use[sessionRecord]().Create(ctx, &sessionRecord{
		Model:     oro.Model{CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt},
		SessionID: value.ID, OwnerID: value.OwnerID, Title: value.Title, ModelName: value.Model, AssistantID: value.AssistantID,
	})
	if errors.Is(err, oro.ErrConflict) {
		return errors.Join(session.ErrConflict, err)
	}
	return err
}

func (store *Store) Get(ctx context.Context, ownerID, id string) (session.Session, error) {
	value, err := store.DB.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).First(ctx)
	if err != nil {
		return session.Session{}, err
	}
	if value == nil {
		return session.Session{}, session.ErrNotFound
	}
	return fromRecord(value), nil
}

func (store *Store) List(ctx context.Context, ownerID string) ([]session.Session, error) {
	rows, err := store.DB.Use[sessionRecord]().Where("OwnerID", ownerID).OrderByDesc("UpdatedAt").OrderByDesc("ID").Get(ctx)
	if err != nil {
		return nil, err
	}
	return fromRecords(rows), nil
}

// ListAll lists metadata across owners. Callers must authorize administrative access.
func (store *Store) ListAll(ctx context.Context, keyword string, limit, offset int) ([]session.Session, int64, error) {
	if limit <= 0 || offset < 0 {
		return nil, 0, fmt.Errorf("ai session orostore: invalid page bounds")
	}
	query := store.DB.Use[sessionRecord]()
	if keyword = strings.TrimSpace(keyword); keyword != "" {
		query = query.Where(oro.Field("Title").Contains(keyword))
	}
	total, err := query.Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	if int64(offset) >= total {
		return []session.Session{}, total, nil
	}
	rows, err := query.OrderByDesc("UpdatedAt").OrderByDesc("ID").Limit(limit).Offset(offset).Get(ctx)
	if err != nil {
		return nil, 0, err
	}
	return fromRecords(rows), total, nil
}

// FindByID looks up metadata across owners. Callers must authorize administrative access.
func (store *Store) FindByID(ctx context.Context, id string) (*session.Session, error) {
	row, err := store.DB.Use[sessionRecord]().Where("SessionID", id).First(ctx)
	if err != nil || row == nil {
		return nil, err
	}
	value := fromRecord(row)
	return &value, nil
}

func fromRecords(rows []*sessionRecord) []session.Session {
	result := make([]session.Session, len(rows))
	for index, row := range rows {
		result[index] = fromRecord(row)
	}
	return result
}

func (store *Store) SetModel(ctx context.Context, ownerID, id, modelName string) error {
	if _, err := store.Get(ctx, ownerID, id); err != nil {
		return err
	}
	_, err := store.DB.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Update(ctx, oro.Map{"ModelName": modelName, "UpdatedAt": time.Now().UTC()})
	return err
}

func (store *Store) Append(ctx context.Context, ownerID, id string, value *schema.Message) error {
	if value == nil {
		return fmt.Errorf("ai session orostore: message is required")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return store.mutate(ctx, ownerID, id, func(ctx context.Context, tx *oro.DB) error {
		last, err := tx.Use[messageRecord]().Select("Sequence").Where("SessionID", id).Where("OwnerID", ownerID).OrderByDesc("Sequence").First(ctx)
		if err != nil {
			return err
		}
		next := uint64(1)
		if last != nil {
			next = last.Sequence + 1
		}
		_, err = tx.Use[messageRecord]().Create(ctx, &messageRecord{
			Model:     oro.Model{CreatedAt: time.Now().UTC()},
			SessionID: id, OwnerID: ownerID, Sequence: next, Message: string(encoded),
		})
		if err != nil {
			return err
		}
		_, err = tx.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Update(ctx, oro.Map{"UpdatedAt": time.Now().UTC()})
		return err
	})
}

func (store *Store) History(ctx context.Context, ownerID, id string) ([]session.Message, error) {
	if _, err := store.Get(ctx, ownerID, id); err != nil {
		return nil, err
	}
	rows, err := store.DB.Use[messageRecord]().Where("SessionID", id).Where("OwnerID", ownerID).OrderBy("Sequence").Get(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]session.Message, 0, len(rows))
	for _, row := range rows {
		var message schema.Message
		if err := json.Unmarshal([]byte(row.Message), &message); err != nil {
			return nil, fmt.Errorf("decode session message %d: %w", row.Sequence, err)
		}
		result = append(result, session.Message{Sequence: row.Sequence, Value: &message, CreatedAt: row.CreatedAt})
	}
	return result, nil
}

func fromRecord(value *sessionRecord) session.Session {
	return session.Session{ID: value.SessionID, OwnerID: value.OwnerID, Title: value.Title, Model: value.ModelName, AssistantID: value.AssistantID, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt}
}

func (store *Checkpoints) Get(ctx context.Context, id string) ([]byte, bool, error) {
	if store == nil || store.DB == nil {
		return nil, false, fmt.Errorf("ai session orostore: database is required")
	}
	if id == "" {
		return nil, false, fmt.Errorf("ai session orostore: checkpoint id is required")
	}
	value, err := store.DB.Use[checkpointRecord]().Where("CheckpointID", id).First(ctx)
	if err != nil || value == nil {
		return nil, false, err
	}
	return append([]byte(nil), value.Data...), true, nil
}

func (store *Checkpoints) Set(ctx context.Context, id string, data []byte) error {
	if store == nil || store.DB == nil {
		return fmt.Errorf("ai session orostore: database is required")
	}
	if id == "" {
		return fmt.Errorf("ai session orostore: checkpoint id is required")
	}
	_, err := store.DB.Use[checkpointRecord]().Upsert(ctx, &checkpointRecord{CheckpointID: id, Data: append([]byte(nil), data...)}, oro.ConflictBy("CheckpointID").Update("Data"))
	return err
}

func (store *Checkpoints) Delete(ctx context.Context, id string) error {
	if store == nil || store.DB == nil {
		return fmt.Errorf("ai session orostore: database is required")
	}
	if id == "" {
		return fmt.Errorf("ai session orostore: checkpoint id is required")
	}
	_, err := store.DB.Use[checkpointRecord]().Where("CheckpointID", id).Delete(ctx)
	return err
}
