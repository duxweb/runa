package orostore

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/duxweb/oro"
	"github.com/duxweb/runa/ai/session"
)

func (store *Store) Rename(ctx context.Context, ownerID, id, title string) error {
	if _, err := store.Get(ctx, ownerID, id); err != nil {
		return err
	}
	_, err := store.DB.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Update(ctx, oro.Map{"Title": title, "UpdatedAt": time.Now().UTC()})
	return err
}

// mutate serializes edits with appends and participates in caller-owned
// transactions, including their rollback and savepoint semantics.
func (store *Store) mutate(ctx context.Context, ownerID, id string, fn func(context.Context, *oro.DB) error) error {
	return store.DB.TransactionContext(ctx, func(ctx context.Context) error {
		tx := oro.TxFromContext(ctx, store.DB)
		parent, err := tx.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).LockForUpdate().First(ctx)
		if err != nil {
			return err
		}
		if parent == nil {
			return session.ErrNotFound
		}
		return fn(ctx, tx)
	})
}

func (store *Store) Delete(ctx context.Context, ownerID, id string) error {
	return store.mutate(ctx, ownerID, id, func(ctx context.Context, tx *oro.DB) error {
		if _, err := tx.Use[messageRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Delete(ctx); err != nil {
			return err
		}
		if _, err := tx.Use[checkpointRecord]().Where("CheckpointID", id).Delete(ctx); err != nil {
			return err
		}
		_, err := tx.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Delete(ctx)
		return err
	})
}

// ReplaceHistory atomically replaces an owner's history after an explicit edit.
func (store *Store) ReplaceHistory(ctx context.Context, ownerID, id string, messages []*schema.Message) error {
	rows := make([]*messageRecord, len(messages))
	for index, message := range messages {
		if message == nil {
			return session.ErrNotFound
		}
		encoded, err := json.Marshal(message)
		if err != nil {
			return err
		}
		rows[index] = &messageRecord{Model: oro.Model{CreatedAt: time.Now().UTC()}, SessionID: id, OwnerID: ownerID, Sequence: uint64(index + 1), Message: string(encoded)}
	}
	return store.mutate(ctx, ownerID, id, func(ctx context.Context, tx *oro.DB) error {
		if _, err := tx.Use[messageRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Delete(ctx); err != nil {
			return err
		}
		if len(rows) > 0 {
			if _, err := tx.Use[messageRecord]().CreateMany(ctx, rows); err != nil {
				return err
			}
		}
		_, err := tx.Use[sessionRecord]().Where("SessionID", id).Where("OwnerID", ownerID).Update(ctx, oro.Map{"UpdatedAt": time.Now().UTC()})
		return err
	})
}

// UpdateExtra changes UI metadata on the last native assistant message of a reply.
func (store *Store) UpdateExtra(ctx context.Context, ownerID, id, messageID, key string, value any) error {
	return store.mutate(ctx, ownerID, id, func(ctx context.Context, tx *oro.DB) error {
		q := tx.Use[messageRecord]().Where("SessionID", id).Where("OwnerID", ownerID).OrderByDesc("Sequence")
		for rows, err := range q.ChunkSeq(ctx, 32) {
			if err != nil {
				return err
			}
			for _, row := range rows {
				var message schema.Message
				if err := json.Unmarshal([]byte(row.Message), &message); err != nil {
					return err
				}
				if message.Role != schema.Assistant || message.Extra["id"] != messageID {
					continue
				}
				if message.Extra == nil {
					message.Extra = make(map[string]any)
				}
				message.Extra[key] = value
				encoded, err := json.Marshal(message)
				if err != nil {
					return err
				}
				_, err = tx.Use[messageRecord]().Where("ID", row.ID).Where("OwnerID", ownerID).Update(ctx, oro.Map{"Message": string(encoded)})
				return err
			}
		}
		return session.ErrNotFound
	})
}
