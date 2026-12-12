package event

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

type rawTestPayload struct {
	Value int `json:"value"`
}

func TestRawListenersShareOrderAndWritePayloadBack(t *testing.T) {
	registry := New()
	var order []string
	payload := &rawTestPayload{Value: 1}
	registry.On("counter.changed", func(_ context.Context, event *EventOf[*rawTestPayload]) error {
		order = append(order, "typed-before")
		event.Payload.Value++
		return nil
	}, Priority(30), ListenerName("typed-before"))
	registry.OnRaw("counter.changed", func(_ context.Context, event *RawEvent) error {
		order = append(order, "raw")
		var value rawTestPayload
		if err := json.Unmarshal(event.Payload, &value); err != nil {
			return err
		}
		value.Value += 10
		event.Payload, _ = json.Marshal(value)
		return nil
	}, Priority(20), ListenerName("raw"))
	registry.On("counter.changed", func(_ context.Context, event *EventOf[*rawTestPayload]) error {
		order = append(order, "typed-after")
		if event.Payload.Value != 12 {
			t.Fatalf("payload value = %d, want 12", event.Payload.Value)
		}
		event.Payload.Value++
		return nil
	}, Priority(10), ListenerName("typed-after"))

	if err := registry.Emit(context.Background(), "counter.changed", payload); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(order, []string{"typed-before", "raw", "typed-after"}) {
		t.Fatalf("listener order = %v", order)
	}
	if payload.Value != 13 {
		t.Fatalf("emitter payload value = %d, want 13", payload.Value)
	}
}

func TestEmitRawDispatchesTypedAndRawListenersInOrder(t *testing.T) {
	registry := New()
	var order []string
	registry.On("counter.changed", func(_ context.Context, event *EventOf[*rawTestPayload]) error {
		order = append(order, "typed")
		event.Payload.Value++
		return nil
	}, Priority(20), ListenerName("typed"))
	registry.OnRaw("counter.changed", func(_ context.Context, event *RawEvent) error {
		order = append(order, "raw")
		var value rawTestPayload
		if err := json.Unmarshal(event.Payload, &value); err != nil {
			return err
		}
		value.Value *= 2
		encoded, err := json.Marshal(value)
		event.Payload = encoded
		return err
	}, Priority(10), ListenerName("raw"))

	payload := json.RawMessage(`{"value":3}`)
	if err := registry.EmitRaw(context.Background(), "counter.changed", &payload); err != nil {
		t.Fatal(err)
	}
	var result rawTestPayload
	if err := json.Unmarshal(payload, &result); err != nil {
		t.Fatal(err)
	}
	if result.Value != 8 || !reflect.DeepEqual(order, []string{"typed", "raw"}) {
		t.Fatalf("result = %#v, listeners = %v", result, order)
	}
}

func TestIsolatedListenerErrorDoesNotStopEmission(t *testing.T) {
	registry := New()
	var called []string
	registry.On("user.created", func(context.Context, *EventOf[string]) error {
		called = append(called, "failed")
		return errors.New("listener failed")
	}, Priority(10), ListenerName("isolated"), Isolate())
	registry.On("user.created", func(context.Context, *EventOf[string]) error {
		called = append(called, "continued")
		return nil
	}, ListenerName("continued"))

	if err := registry.Emit(context.Background(), "user.created", "user-1"); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(called, []string{"failed", "continued"}) {
		t.Fatalf("listeners called = %v", called)
	}
	if info := registry.Info(); len(info) != 2 || !info[0].Isolated {
		t.Fatalf("listener info = %#v", info)
	}
}

func TestOffRemovesListenerAfterFreeze(t *testing.T) {
	registry := New()
	registry.On("user.created", func(context.Context, *EventOf[string]) error { return nil }, ListenerName("plugin.listener"))
	if err := registry.Freeze(); err != nil {
		t.Fatal(err)
	}
	if !registry.Off("user.created", "plugin.listener") {
		t.Fatal("Off() = false, want true")
	}
	if registry.Off("user.created", "plugin.listener") {
		t.Fatal("Off() removed an unregistered listener")
	}
	if err := registry.Emit(context.Background(), "user.created", "user-1"); err != nil {
		t.Fatal(err)
	}
}

func TestOffRemovesAllMatchingListenersAndEmitRawRejectsNullPointer(t *testing.T) {
	registry := New()
	calls := 0
	registry.On("dup.event", func(context.Context, *EventOf[*rawTestPayload]) error {
		calls++
		return nil
	}, ListenerName("plugin.dup"))
	registry.On("dup.event", func(context.Context, *EventOf[*rawTestPayload]) error {
		calls++
		return nil
	}, ListenerName("plugin.dup"))

	nullPayload := json.RawMessage(`null`)
	if err := registry.EmitRaw(context.Background(), "dup.event", &nullPayload); err == nil {
		t.Fatal("expected null payload for pointer listener to error")
	}

	if !registry.Off("dup.event", "plugin.dup") {
		t.Fatal("Off() = false, want true")
	}
	payload := &rawTestPayload{Value: 1}
	if err := registry.Emit(context.Background(), "dup.event", payload); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatalf("calls = %d, want 0 after Off()", calls)
	}
}

func TestListenerFlagTracksRegistration(t *testing.T) {
	registry := New()
	registry.On("drivers", func(context.Context, *EventOf[int]) error { return nil }, ListenerName("first"), Meta("local", true))
	if !registry.HasListenerFlag("drivers", "local") || registry.HasListenerFlag("other", "local") || registry.HasListenerFlag("drivers", "unknown") {
		t.Fatal("unexpected event flags")
	}
	registry.Off("drivers", "first")
	if registry.HasListenerFlag("drivers", "local") {
		t.Fatal("flag retained after unregister")
	}
}
