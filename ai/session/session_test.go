package session

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func TestMemoryStoreEnforcesOwnershipAndKeepsNativeMessages(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	if err := store.Create(ctx, Session{ID: "s-1", OwnerID: "u-1", Model: "openai/gpt"}); err != nil {
		t.Fatal(err)
	}
	message := schema.UserMessage("hello")
	if err := store.Append(ctx, "u-1", "s-1", message); err != nil {
		t.Fatal(err)
	}
	message.Content = "changed"
	history, err := store.History(ctx, "u-1", "s-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Value.Content != "hello" {
		t.Fatalf("history = %#v", history)
	}
	if _, err := store.Get(ctx, "u-2", "s-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-owner read = %v", err)
	}
}

func TestMemoryCheckpointsCopiesAndDeletesValues(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryCheckpoints()
	value := []byte{1, 2, 3}
	if err := store.Set(ctx, "session-1", value); err != nil {
		t.Fatal(err)
	}
	value[0] = 9
	stored, exists, err := store.Get(ctx, "session-1")
	if err != nil || !exists || stored[0] != 1 {
		t.Fatalf("checkpoint = %v, %v, %v", stored, exists, err)
	}
	stored[1] = 9
	stored, exists, err = store.Get(ctx, "session-1")
	if err != nil || !exists || stored[1] != 2 {
		t.Fatalf("checkpoint was not copied on read: %v, %v, %v", stored, exists, err)
	}
	if err := store.Delete(ctx, "session-1"); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := store.Get(ctx, "session-1"); err != nil || exists {
		t.Fatalf("deleted checkpoint exists = %v, err = %v", exists, err)
	}
}

func TestMemoryStoreCloneMutationIsolation(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	if err := store.Create(ctx, Session{ID: "s-clone", OwnerID: "u-1", Model: "openai/gpt"}); err != nil {
		t.Fatal(err)
	}

	idx := 0
	imgURL := "https://example.com/a.png"
	msg := &schema.Message{
		Role:    schema.Assistant,
		Content: "original",
		MultiContent: []schema.ChatMessagePart{
			{
				Type: schema.ChatMessagePartTypeImageURL,
				ImageURL: &schema.ChatMessageImageURL{
					URL:   "https://example.com/legacy.png",
					Extra: map[string]any{"k": "v1"},
				},
			},
		},
		UserInputMultiContent: []schema.MessageInputPart{
			{
				Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{
					MessagePartCommon: schema.MessagePartCommon{
						URL:   &imgURL,
						Extra: map[string]any{"common": "orig"},
					},
					Detail: schema.ImageURLDetailHigh,
				},
				Extra: map[string]any{"part": "orig"},
			},
		},
		AssistantGenMultiContent: []schema.MessageOutputPart{
			{
				Type:      schema.ChatMessagePartTypeReasoning,
				Reasoning: &schema.MessageOutputReasoning{Text: "thought", Signature: "sig-1"},
				Extra:     map[string]any{"out": "orig"},
			},
		},
		ToolCalls: []schema.ToolCall{
			{
				Index:    &idx,
				ID:       "call-1",
				Type:     "function",
				Function: schema.FunctionCall{Name: "search", Arguments: `{"q":"runa"}`},
				Extra:    map[string]any{"tc": "orig"},
			},
		},
		ResponseMeta: &schema.ResponseMeta{
			FinishReason: "stop",
			Usage:        &schema.TokenUsage{PromptTokens: 10, CompletionTokens: 20, TotalTokens: 30},
			LogProbs: &schema.LogProbs{
				Content: []schema.LogProb{
					{
						Token: "ok",
						Bytes: []int64{111, 107},
						TopLogProbs: []schema.TopLogProb{
							{Token: "ok", Bytes: []int64{111, 107}},
						},
					},
				},
			},
		},
		Extra: map[string]any{
			"nested": map[string]any{"flag": true},
			"tags":   []string{"a", "b"},
			"raw":    []byte("abc"),
		},
	}

	if err := store.Append(ctx, "u-1", "s-clone", msg); err != nil {
		t.Fatal(err)
	}

	// Mutate original message after Append
	msg.Content = "mutated"
	*msg.ToolCalls[0].Index = 99
	msg.ToolCalls[0].Function.Name = "mutated"
	msg.ToolCalls[0].Extra["tc"] = "mutated"
	msg.MultiContent[0].ImageURL.URL = "mutated"
	msg.MultiContent[0].ImageURL.Extra["k"] = "mutated"
	*msg.UserInputMultiContent[0].Image.URL = "mutated"
	msg.UserInputMultiContent[0].Image.Extra["common"] = "mutated"
	msg.UserInputMultiContent[0].Extra["part"] = "mutated"
	msg.AssistantGenMultiContent[0].Reasoning.Text = "mutated"
	msg.AssistantGenMultiContent[0].Extra["out"] = "mutated"
	msg.ResponseMeta.Usage.TotalTokens = 999
	msg.ResponseMeta.LogProbs.Content[0].Bytes[0] = 0
	msg.ResponseMeta.LogProbs.Content[0].TopLogProbs[0].Bytes[0] = 0
	msg.Extra["nested"].(map[string]any)["flag"] = false
	msg.Extra["tags"].([]string)[0] = "z"
	msg.Extra["raw"].([]byte)[0] = 'x'

	assertStored := func(t *testing.T, got *schema.Message) {
		t.Helper()
		if got.Content != "original" {
			t.Fatalf("Content = %q", got.Content)
		}
		if *got.ToolCalls[0].Index != 0 || got.ToolCalls[0].Function.Name != "search" || got.ToolCalls[0].Extra["tc"] != "orig" {
			t.Fatalf("ToolCalls = %#v", got.ToolCalls[0])
		}
		if got.MultiContent[0].ImageURL.URL != "https://example.com/legacy.png" || got.MultiContent[0].ImageURL.Extra["k"] != "v1" {
			t.Fatalf("MultiContent = %#v", got.MultiContent[0].ImageURL)
		}
		if *got.UserInputMultiContent[0].Image.URL != "https://example.com/a.png" ||
			got.UserInputMultiContent[0].Image.Extra["common"] != "orig" ||
			got.UserInputMultiContent[0].Extra["part"] != "orig" {
			t.Fatalf("UserInputMultiContent = %#v", got.UserInputMultiContent[0])
		}
		if got.AssistantGenMultiContent[0].Reasoning.Text != "thought" || got.AssistantGenMultiContent[0].Extra["out"] != "orig" {
			t.Fatalf("AssistantGenMultiContent = %#v", got.AssistantGenMultiContent[0])
		}
		if got.ResponseMeta.Usage.TotalTokens != 30 ||
			got.ResponseMeta.LogProbs.Content[0].Bytes[0] != 111 ||
			got.ResponseMeta.LogProbs.Content[0].TopLogProbs[0].Bytes[0] != 111 {
			t.Fatalf("ResponseMeta = %#v", got.ResponseMeta)
		}
		if got.Extra["nested"].(map[string]any)["flag"] != true ||
			got.Extra["tags"].([]string)[0] != "a" ||
			string(got.Extra["raw"].([]byte)) != "abc" {
			t.Fatalf("Extra = %#v", got.Extra)
		}
	}

	history1, err := store.History(ctx, "u-1", "s-clone")
	if err != nil {
		t.Fatal(err)
	}
	assertStored(t, history1[0].Value)

	// Mutate returned History message and verify subsequent History read is isolated
	got1 := history1[0].Value
	got1.Content = "mutated-read"
	*got1.ToolCalls[0].Index = 77
	got1.ToolCalls[0].Extra["tc"] = "mutated-read"
	*got1.UserInputMultiContent[0].Image.URL = "mutated-read"
	got1.ResponseMeta.Usage.TotalTokens = 777
	got1.Extra["nested"].(map[string]any)["flag"] = false
	got1.Extra["tags"].([]string)[0] = "y"
	got1.Extra["raw"].([]byte)[0] = 'y'

	history2, err := store.History(ctx, "u-1", "s-clone")
	if err != nil {
		t.Fatal(err)
	}
	assertStored(t, history2[0].Value)
}

func BenchmarkMemoryStoreHistory(b *testing.B) {
	ctx := context.Background()
	store := NewMemoryStore()
	if err := store.Create(ctx, Session{ID: "bench-s", OwnerID: "u-1", Model: "openai/gpt"}); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		idx := i
		msg := &schema.Message{
			Role:    schema.Assistant,
			Content: fmt.Sprintf("assistant turn %d with some realistic payload text", i),
			ToolCalls: []schema.ToolCall{
				{
					Index:    &idx,
					ID:       fmt.Sprintf("call-%d", i),
					Type:     "function",
					Function: schema.FunctionCall{Name: "lookup", Arguments: `{"id":123,"verbose":true}`},
					Extra:    map[string]any{"source": "tool"},
				},
			},
			ResponseMeta: &schema.ResponseMeta{
				FinishReason: "stop",
				Usage:        &schema.TokenUsage{PromptTokens: 100, CompletionTokens: 50, TotalTokens: 150},
			},
			Extra: map[string]any{
				"turn": i,
				"meta": map[string]any{"model": "gpt", "cached": true},
			},
		}
		if err := store.Append(ctx, "u-1", "bench-s", msg); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items, err := store.History(ctx, "u-1", "bench-s")
		if err != nil || len(items) != 50 {
			b.Fatalf("history len=%d err=%v", len(items), err)
		}
	}
}

func TestHistoryIsolatesTypedConversationParts(t *testing.T) {
	store := NewMemoryStore()
	ctx := t.Context()
	if err := store.Create(ctx, Session{ID: "s", OwnerID: "u"}); err != nil {
		t.Fatal(err)
	}
	parts := []map[string]any{{"type": "context", "items": []map[string]any{{"id": "original"}}}}
	msg := schema.UserMessage("question")
	msg.Extra = map[string]any{"parts": parts}
	if err := store.Append(ctx, "u", "s", msg); err != nil {
		t.Fatal(err)
	}
	parts[0]["items"].([]map[string]any)[0]["id"] = "changed"
	for range 2 {
		rows, err := store.History(ctx, "u", "s")
		if err != nil {
			t.Fatal(err)
		}
		item := rows[0].Value.Extra["parts"].([]map[string]any)[0]["items"].([]map[string]any)[0]
		if item["id"] != "original" {
			t.Fatal("metadata aliases a caller-owned value")
		}
		item["id"] = "edited history"
	}
}
