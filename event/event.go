package event

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"time"

	"github.com/duxweb/runa/core"
	runalog "github.com/duxweb/runa/log"
	"github.com/duxweb/runa/task"
)

// EventOf stores one emitted event.
type EventOf[T any] struct {
	Name    string
	Payload T
	Meta    core.Map
	Time    time.Time
}

// RawEvent exposes a JSON event payload to a listener that does not share the
// emitter's Go payload type.
type RawEvent struct {
	Name    string
	Payload json.RawMessage
	Meta    core.Map
	Time    time.Time
}

// RawListener handles a JSON event payload.
type RawListener func(ctx context.Context, event *RawEvent) error

// Listener handles an event payload.
type Listener[T any] func(ctx context.Context, event *EventOf[T]) error

// ListenerOption configures a listener.
type ListenerOption interface {
	ApplyEventListener(*ListenerOptions)
}

// EmitOption configures one emit call.
type EmitOption interface {
	ApplyEventEmit(*EmitOptions)
}

// ListenerOptions stores listener settings.
type ListenerOptions struct {
	Name     string
	Priority int
	Queue    string
	Isolated bool
	Meta     core.Map
}

// EmitOptions stores emit settings.
type EmitOptions struct {
	Meta core.Map
}

// Info describes one registered event listener.
type Info struct {
	Name     string
	Payload  string
	Listener string
	Priority int
	Queue    string
	Async    bool
	Isolated bool
	Source   string
	Meta     core.Map
}

// AsyncDispatcher receives async event listener messages.
type AsyncDispatcher interface {
	Dispatch(ctx context.Context, message task.Message) (string, error)
}

// Dispatcher sets the async dispatcher.
func (registry *Registry) Dispatcher(dispatcher AsyncDispatcher) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.dispatcher = dispatcher
}

// HasDispatcher reports whether an async dispatcher is configured.
func (registry *Registry) HasDispatcher() bool {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	return registry.dispatcher != nil
}

// On registers a typed event listener.
func (registry *Registry) On[T any](name string, listener Listener[T], options ...ListenerOption) {
	if name == "" || listener == nil {
		return
	}
	opts := ListenerOptions{Meta: make(core.Map)}
	for _, option := range options {
		if option != nil {
			option.ApplyEventListener(&opts)
		}
	}
	payloadType := core.TypeOf[T]()
	entry := listenerEntry{
		event:       name,
		listener:    opts.Name,
		priority:    opts.Priority,
		queue:       opts.Queue,
		isolated:    opts.Isolated,
		meta:        core.CloneMap(opts.Meta),
		payloadType: payloadType,
		payloadName: core.TypeName(payloadType),
		call: func(ctx context.Context, eventName string, payload any, meta core.Map) error {
			value, ok := payload.(T)
			if !ok {
				return fmt.Errorf("event %s payload type mismatch: got %T want %s", eventName, payload, core.TypeName(payloadType))
			}
			return listener(ctx, &EventOf[T]{Name: eventName, Payload: value, Meta: meta, Time: core.Now()})
		},
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	existing := registry.listeners[name]
	if entry.listener == "" {
		entry.listener = nextDefaultListenerName(payloadType, existing)
	}
	next := make([]listenerEntry, len(existing)+1)
	copy(next, existing)
	next[len(existing)] = entry
	sortListeners(next)
	registry.listeners[name] = next
}

// OnRaw registers a listener that receives and may modify an event's JSON
// payload without requiring the emitter's Go payload type.
func (registry *Registry) OnRaw(name string, listener RawListener, options ...ListenerOption) {
	if name == "" || listener == nil {
		return
	}
	opts := ListenerOptions{Meta: make(core.Map)}
	for _, option := range options {
		if option != nil {
			option.ApplyEventListener(&opts)
		}
	}
	entry := listenerEntry{
		event:       name,
		listener:    opts.Name,
		priority:    opts.Priority,
		queue:       opts.Queue,
		isolated:    opts.Isolated,
		meta:        core.CloneMap(opts.Meta),
		payloadName: "json",
		raw:         true,
		rawCall: func(ctx context.Context, event *RawEvent) error {
			return listener(ctx, event)
		},
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	existing := registry.listeners[name]
	if entry.listener == "" {
		entry.listener = nextDefaultListenerName(reflect.TypeOf(json.RawMessage{}), existing)
	}
	next := make([]listenerEntry, len(existing)+1)
	copy(next, existing)
	next[len(existing)] = entry
	sortListeners(next)
	registry.listeners[name] = next
}

// Off removes listeners matching an event and listener name. It remains
// available after Freeze so runtime-managed listeners can be unloaded.
func (registry *Registry) Off(name, listener string) bool {
	if name == "" || listener == "" {
		return false
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	entries := registry.listeners[name]
	removed := false
	for _, entry := range entries {
		if entry.listener == listener {
			removed = true
			break
		}
	}
	if !removed {
		return false
	}
	next := make([]listenerEntry, 0, len(entries)-1)
	for _, entry := range entries {
		if entry.listener != listener {
			next = append(next, entry)
		}
	}
	if len(next) == 0 {
		delete(registry.listeners, name)
	} else {
		registry.listeners[name] = next
	}
	return true
}

// Emit emits one typed event.
func (registry *Registry) Emit[T any](ctx context.Context, name string, payload T, options ...EmitOption) error {
	_, err := registry.emit(ctx, name, payload, core.TypeOf[T](), options...)
	return err
}

// EmitRaw publishes JSON through the same ordered listeners as a typed event.
// Changes made by synchronous listeners are written back to the payload.
func (registry *Registry) EmitRaw(ctx context.Context, name string, payload *json.RawMessage, options ...EmitOption) error {
	if payload == nil || !json.Valid(*payload) {
		return fmt.Errorf("event %s payload must be valid JSON", name)
	}
	var value any = *payload
	payloadType := reflect.TypeOf(json.RawMessage{})
	entries, _ := registry.entries(name)
	for _, entry := range entries {
		if entry.raw {
			continue
		}
		payloadType = entry.payloadType
		decoded := reflect.New(payloadType)
		if err := json.Unmarshal(*payload, decoded.Interface()); err != nil {
			return err
		}
		elem := decoded.Elem()
		if payloadType.Kind() == reflect.Pointer && elem.IsNil() {
			return fmt.Errorf("event %s payload cannot be null", name)
		}
		value = elem.Interface()
		break
	}
	result, err := registry.emit(ctx, name, value, payloadType, options...)
	if err != nil {
		return err
	}
	*payload, err = json.Marshal(result)
	return err
}

func (registry *Registry) emit(ctx context.Context, name string, payload any, payloadType reflect.Type, options ...EmitOption) (any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var opts EmitOptions
	for _, option := range options {
		if option != nil {
			option.ApplyEventEmit(&opts)
		}
	}
	entries, dispatcher := registry.entries(name)
	current := payload
	hasMeta := len(opts.Meta) > 0
	for _, entry := range entries {
		if !entry.raw && entry.payloadType != payloadType {
			return current, fmt.Errorf("event %s payload type mismatch: got %s want %s", name, core.TypeName(payloadType), entry.payloadName)
		}
		if entry.queue != "" {
			if dispatcher == nil {
				return current, fmt.Errorf("event %s async dispatcher is not configured", name)
			}
			body, err := json.Marshal(current)
			if err != nil {
				return current, err
			}
			registry.mu.RLock()
			capture := registry.capture
			registry.mu.RUnlock()
			var carried json.RawMessage
			if capture != nil {
				carried = capture(ctx)
			}
			var metaCopy core.Map
			if hasMeta {
				metaCopy = core.CloneMap(opts.Meta)
			}
			_, err = dispatcher.Dispatch(ctx, task.Message{
				Name:    "event:" + name + ":" + entry.listener,
				Payload: body,
				Queue:   entry.queue,
				Meta: core.Map{
					"event":    name,
					"listener": entry.listener,
					"meta":     metaCopy,
					"context":  carried,
				},
			})
			if err != nil {
				if entry.isolated {
					logListenerError(ctx, entry, err)
					continue
				}
				return current, err
			}
			continue
		}
		if entry.raw {
			body, err := json.Marshal(current)
			if err == nil {
				var metaCopy core.Map
				if hasMeta {
					metaCopy = core.CloneMap(opts.Meta)
				}
				rawEvent := &RawEvent{Name: name, Payload: body, Meta: metaCopy, Time: core.Now()}
				err = entry.rawCall(ctx, rawEvent)
				if err == nil {
					current, err = applyRawPayloadValue(current, rawEvent.Payload)
				}
			}
			if err != nil {
				if entry.isolated {
					logListenerError(ctx, entry, err)
					continue
				}
				return current, err
			}
			continue
		}
		var metaCopy core.Map
		if hasMeta {
			metaCopy = core.CloneMap(opts.Meta)
		}
		if err := entry.call(ctx, name, current, metaCopy); err != nil {
			if entry.isolated {
				logListenerError(ctx, entry, err)
				continue
			}
			return current, err
		}
	}
	return current, nil
}

// DispatchMessage executes one queued event listener message.
func (registry *Registry) DispatchMessage(ctx context.Context, message task.Message) error {
	if ctx == nil {
		ctx = context.Background()
	}
	registry.mu.RLock()
	restore := registry.restore
	registry.mu.RUnlock()
	if restore != nil && message.Meta["context"] != nil {
		data, err := json.Marshal(message.Meta["context"])
		if err != nil {
			return err
		}
		ctx = restore(ctx, data)
	}
	eventName, _ := message.Meta["event"].(string)
	listenerName, _ := message.Meta["listener"].(string)
	if eventName == "" || listenerName == "" {
		return fmt.Errorf("event message metadata is invalid")
	}
	entries, _ := registry.entries(eventName)
	var eventMeta core.Map
	if value := message.Meta["meta"]; value != nil {
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &eventMeta); err != nil {
			return err
		}
	}
	for _, entry := range entries {
		if entry.listener != listenerName {
			continue
		}
		if entry.raw {
			err := entry.rawCall(ctx, &RawEvent{
				Name:    eventName,
				Payload: append(json.RawMessage(nil), message.Payload...),
				Meta:    eventMeta,
				Time:    core.Now(),
			})
			if err != nil && entry.isolated {
				logListenerError(ctx, entry, err)
				return nil
			}
			return err
		}
		payload := reflect.New(entry.payloadType).Interface()
		if len(message.Payload) > 0 {
			if err := json.Unmarshal(message.Payload, payload); err != nil {
				return err
			}
		}
		err := entry.call(ctx, eventName, reflect.ValueOf(payload).Elem().Interface(), eventMeta)
		if err != nil && entry.isolated {
			logListenerError(ctx, entry, err)
			return nil
		}
		return err
	}
	return fmt.Errorf("event %s listener %s is not registered", eventName, listenerName)
}

// Freeze validates initial registrations. Runtime listeners remain mutable.
func (registry *Registry) Freeze() error {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	for name, entries := range registry.listeners {
		var payload reflect.Type
		seen := map[string]struct{}{}
		for _, entry := range entries {
			if entry.raw {
				if entry.listener == "" {
					return fmt.Errorf("event %s listener name is required", name)
				}
				if _, ok := seen[entry.listener]; ok {
					return fmt.Errorf("event %s listener %s already registered", name, entry.listener)
				}
				seen[entry.listener] = struct{}{}
				continue
			}
			if payload == nil {
				payload = entry.payloadType
			}
			if payload != entry.payloadType {
				return fmt.Errorf("event %s payload type conflict", name)
			}
			if entry.listener == "" {
				return fmt.Errorf("event %s listener name is required", name)
			}
			if _, ok := seen[entry.listener]; ok {
				return fmt.Errorf("event %s listener %s already registered", name, entry.listener)
			}
			seen[entry.listener] = struct{}{}
		}
	}
	return nil
}

// HasListenerFlag reports whether a listener on name sets a boolean metadata flag.
// It reads only that event's entries without cloning the complete registry.
func (registry *Registry) HasListenerFlag(name, key string) bool {
	entries, _ := registry.entries(name)
	for _, entry := range entries {
		if entry.meta[key] == true {
			return true
		}
	}
	return false
}

// Info returns listener snapshots.
func (registry *Registry) Info() []Info {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	items := make([]Info, 0)
	for name, entries := range registry.listeners {
		for _, entry := range entries {
			items = append(items, Info{
				Name:     name,
				Payload:  entry.payloadName,
				Listener: entry.listener,
				Priority: entry.priority,
				Queue:    entry.queue,
				Async:    entry.queue != "",
				Isolated: entry.isolated,
				Source:   "app",
				Meta:     core.CloneMap(entry.meta),
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Name == items[j].Name {
			return items[i].Priority > items[j].Priority
		}
		return items[i].Name < items[j].Name
	})
	return items
}

func (registry *Registry) entries(name string) ([]listenerEntry, AsyncDispatcher) {
	registry.mu.RLock()
	entries := registry.listeners[name]
	dispatcher := registry.dispatcher
	registry.mu.RUnlock()
	return entries, dispatcher
}

type listenerEntry struct {
	event       string
	listener    string
	priority    int
	queue       string
	isolated    bool
	raw         bool
	meta        core.Map
	payloadType reflect.Type
	payloadName string
	call        func(context.Context, string, any, core.Map) error
	rawCall     func(context.Context, *RawEvent) error
}

func applyRawPayloadValue(current any, payload json.RawMessage) (any, error) {
	payloadType := reflect.TypeOf(current)
	if payloadType == nil {
		var updated any
		if err := json.Unmarshal(payload, &updated); err != nil {
			return current, err
		}
		return updated, nil
	}
	decoded := reflect.New(payloadType)
	if err := json.Unmarshal(payload, decoded.Interface()); err != nil {
		return current, err
	}
	updated := decoded.Elem().Interface()
	currentValue := reflect.ValueOf(current)
	updatedValue := reflect.ValueOf(updated)
	if currentValue.IsValid() && updatedValue.IsValid() && currentValue.Kind() == reflect.Ptr && updatedValue.Kind() == reflect.Ptr && !currentValue.IsNil() && !updatedValue.IsNil() {
		currentValue.Elem().Set(updatedValue.Elem())
		return current, nil
	}
	return updated, nil
}

func logListenerError(ctx context.Context, entry listenerEntry, err error) {
	runalog.Channel(nil, runalog.DefaultName).ErrorContext(ctx, "event listener failed", "event", entry.event, "listener", entry.listener, "err", err)
}

func sortListeners(entries []listenerEntry) {
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].priority > entries[j].priority
	})
}

type listenerOptionFunc func(*ListenerOptions)

func (fn listenerOptionFunc) ApplyEventListener(options *ListenerOptions) { fn(options) }

type emitOptionFunc func(*EmitOptions)

func (fn emitOptionFunc) ApplyEventEmit(options *EmitOptions) { fn(options) }

// Priority sets listener priority.
func Priority(value int) ListenerOption {
	return listenerOptionFunc(func(options *ListenerOptions) { options.Priority = value })
}

// Queue marks the listener as async and sets the target queue.
func Queue(name string) ListenerOption {
	return listenerOptionFunc(func(options *ListenerOptions) { options.Queue = name })
}

// Isolate controls whether a listener error is logged and skipped.
func Isolate(enabled ...bool) ListenerOption {
	value := true
	if len(enabled) > 0 {
		value = enabled[0]
	}
	return listenerOptionFunc(func(options *ListenerOptions) { options.Isolated = value })
}

// ListenerName sets listener name.
func ListenerName(name string) ListenerOption {
	return listenerOptionFunc(func(options *ListenerOptions) { options.Name = name })
}

// Meta sets listener metadata.
func Meta(key string, value any) metaOption { return metaOption{key: key, value: value} }

type metaOption struct {
	key   string
	value any
}

func (option metaOption) ApplyEventListener(options *ListenerOptions) {
	if options.Meta == nil {
		options.Meta = make(core.Map)
	}
	options.Meta[option.key] = option.value
}

func (option metaOption) ApplyEventEmit(options *EmitOptions) {
	if options.Meta == nil {
		options.Meta = make(core.Map)
	}
	options.Meta[option.key] = option.value
}

func defaultListenerName(payload reflect.Type, index int) string {
	name := core.TypeName(payload)
	if name == "" {
		name = "listener"
	}
	return fmt.Sprintf("%s#%d", name, index)
}

func nextDefaultListenerName(payload reflect.Type, entries []listenerEntry) string {
	for index := 1; ; index++ {
		name := defaultListenerName(payload, index)
		used := false
		for _, entry := range entries {
			if entry.listener == name {
				used = true
				break
			}
		}
		if !used {
			return name
		}
	}
}
