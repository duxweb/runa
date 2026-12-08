package session

import (
	"context"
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
	copied := cloneMessage(value)
	store.mu.Lock()
	defer store.mu.Unlock()
	session, exists := store.sessions[id]
	if !exists || session.OwnerID != ownerID {
		return ErrNotFound
	}
	items := store.messages[id]
	items = append(items, Message{Sequence: uint64(len(items) + 1), Value: copied, CreatedAt: time.Now().UTC()})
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
		items[index].Value = cloneMessage(items[index].Value)
	}
	return items, nil
}

func cloneMessage(msg *schema.Message) *schema.Message {
	if msg == nil {
		return nil
	}
	cp := *msg
	if len(msg.MultiContent) > 0 {
		cp.MultiContent = make([]schema.ChatMessagePart, len(msg.MultiContent))
		for i, part := range msg.MultiContent {
			cp.MultiContent[i] = cloneChatMessagePart(part)
		}
	}
	if len(msg.UserInputMultiContent) > 0 {
		cp.UserInputMultiContent = make([]schema.MessageInputPart, len(msg.UserInputMultiContent))
		for i, part := range msg.UserInputMultiContent {
			cp.UserInputMultiContent[i] = cloneMessageInputPart(part)
		}
	}
	if len(msg.AssistantGenMultiContent) > 0 {
		cp.AssistantGenMultiContent = make([]schema.MessageOutputPart, len(msg.AssistantGenMultiContent))
		for i, part := range msg.AssistantGenMultiContent {
			cp.AssistantGenMultiContent[i] = cloneMessageOutputPart(part)
		}
	}
	if len(msg.ToolCalls) > 0 {
		cp.ToolCalls = make([]schema.ToolCall, len(msg.ToolCalls))
		for i, tc := range msg.ToolCalls {
			tcCopy := tc
			if tc.Index != nil {
				idx := *tc.Index
				tcCopy.Index = &idx
			}
			tcCopy.Extra = cloneMap(tc.Extra)
			cp.ToolCalls[i] = tcCopy
		}
	}
	if msg.ResponseMeta != nil {
		cp.ResponseMeta = cloneResponseMeta(msg.ResponseMeta)
	}
	cp.Extra = cloneMap(msg.Extra)
	return &cp
}

func cloneChatMessagePart(part schema.ChatMessagePart) schema.ChatMessagePart {
	cp := part
	if part.ImageURL != nil {
		v := *part.ImageURL
		v.Extra = cloneMap(part.ImageURL.Extra)
		cp.ImageURL = &v
	}
	if part.AudioURL != nil {
		v := *part.AudioURL
		v.Extra = cloneMap(part.AudioURL.Extra)
		cp.AudioURL = &v
	}
	if part.VideoURL != nil {
		v := *part.VideoURL
		v.Extra = cloneMap(part.VideoURL.Extra)
		cp.VideoURL = &v
	}
	if part.FileURL != nil {
		v := *part.FileURL
		v.Extra = cloneMap(part.FileURL.Extra)
		cp.FileURL = &v
	}
	return cp
}

func cloneMessagePartCommon(common schema.MessagePartCommon) schema.MessagePartCommon {
	cp := common
	if common.URL != nil {
		v := *common.URL
		cp.URL = &v
	}
	if common.Base64Data != nil {
		v := *common.Base64Data
		cp.Base64Data = &v
	}
	if common.FileID != nil {
		v := *common.FileID
		cp.FileID = &v
	}
	cp.Extra = cloneMap(common.Extra)
	return cp
}

func cloneMessageInputPart(part schema.MessageInputPart) schema.MessageInputPart {
	cp := part
	if part.Image != nil {
		v := *part.Image
		v.MessagePartCommon = cloneMessagePartCommon(part.Image.MessagePartCommon)
		cp.Image = &v
	}
	if part.Audio != nil {
		v := *part.Audio
		v.MessagePartCommon = cloneMessagePartCommon(part.Audio.MessagePartCommon)
		cp.Audio = &v
	}
	if part.Video != nil {
		v := *part.Video
		v.MessagePartCommon = cloneMessagePartCommon(part.Video.MessagePartCommon)
		cp.Video = &v
	}
	if part.File != nil {
		v := *part.File
		v.MessagePartCommon = cloneMessagePartCommon(part.File.MessagePartCommon)
		cp.File = &v
	}
	if part.ToolSearchResult != nil {
		res := &schema.ToolSearchResult{}
		if len(part.ToolSearchResult.Tools) > 0 {
			res.Tools = make([]*schema.ToolInfo, len(part.ToolSearchResult.Tools))
			for i, tool := range part.ToolSearchResult.Tools {
				if tool == nil {
					continue
				}
				tCopy := *tool
				tCopy.Extra = cloneMap(tool.Extra)
				res.Tools[i] = &tCopy
			}
		}
		cp.ToolSearchResult = res
	}
	cp.Extra = cloneMap(part.Extra)
	return cp
}

func cloneMessageOutputPart(part schema.MessageOutputPart) schema.MessageOutputPart {
	cp := part
	if part.Image != nil {
		v := *part.Image
		v.MessagePartCommon = cloneMessagePartCommon(part.Image.MessagePartCommon)
		cp.Image = &v
	}
	if part.Audio != nil {
		v := *part.Audio
		v.MessagePartCommon = cloneMessagePartCommon(part.Audio.MessagePartCommon)
		cp.Audio = &v
	}
	if part.Video != nil {
		v := *part.Video
		v.MessagePartCommon = cloneMessagePartCommon(part.Video.MessagePartCommon)
		cp.Video = &v
	}
	if part.Reasoning != nil {
		v := *part.Reasoning
		cp.Reasoning = &v
	}
	if part.StreamingMeta != nil {
		v := *part.StreamingMeta
		cp.StreamingMeta = &v
	}
	cp.Extra = cloneMap(part.Extra)
	return cp
}

func cloneResponseMeta(meta *schema.ResponseMeta) *schema.ResponseMeta {
	if meta == nil {
		return nil
	}
	cp := *meta
	if meta.Usage != nil {
		u := *meta.Usage
		cp.Usage = &u
	}
	if meta.LogProbs != nil {
		lp := &schema.LogProbs{}
		if len(meta.LogProbs.Content) > 0 {
			lp.Content = make([]schema.LogProb, len(meta.LogProbs.Content))
			for i, item := range meta.LogProbs.Content {
				itemCopy := item
				if len(item.Bytes) > 0 {
					itemCopy.Bytes = append([]int64(nil), item.Bytes...)
				}
				if len(item.TopLogProbs) > 0 {
					itemCopy.TopLogProbs = make([]schema.TopLogProb, len(item.TopLogProbs))
					for j, top := range item.TopLogProbs {
						topCopy := top
						if len(top.Bytes) > 0 {
							topCopy.Bytes = append([]int64(nil), top.Bytes...)
						}
						itemCopy.TopLogProbs[j] = topCopy
					}
				}
				lp.Content[i] = itemCopy
			}
		}
		cp.LogProbs = lp
	}
	return &cp
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	dst := make(map[string]any, len(src))
	for k, v := range src {
		dst[k] = cloneAny(v)
	}
	return dst
}

func cloneAny(v any) any {
	switch typed := v.(type) {
	case map[string]any:
		return cloneMap(typed)
	case map[string]string:
		if typed == nil {
			return nil
		}
		dst := make(map[string]string, len(typed))
		for k, val := range typed {
			dst[k] = val
		}
		return dst
	case []any:
		if typed == nil {
			return nil
		}
		dst := make([]any, len(typed))
		for i, item := range typed {
			dst[i] = cloneAny(item)
		}
		return dst
	case []string:
		if typed == nil {
			return nil
		}
		return append([]string(nil), typed...)
	case []byte:
		if typed == nil {
			return nil
		}
		return append([]byte(nil), typed...)
	case []int:
		if typed == nil {
			return nil
		}
		return append([]int(nil), typed...)
	case []int64:
		if typed == nil {
			return nil
		}
		return append([]int64(nil), typed...)
	case []float64:
		if typed == nil {
			return nil
		}
		return append([]float64(nil), typed...)
	case []bool:
		if typed == nil {
			return nil
		}
		return append([]bool(nil), typed...)
	default:
		return v
	}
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
