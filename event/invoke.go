package event

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/duxweb/runa/core"
)

// InvokeRawListener invokes exactly one named listener and writes its JSON
// changes back to payload. It is the transport boundary for process plugins.
func (registry *Registry) InvokeRawListener(ctx context.Context, name, listener string, payload *json.RawMessage, meta core.Map) error {
	if payload == nil || !json.Valid(*payload) {
		return fmt.Errorf("event %s requires a JSON payload", name)
	}
	entries, _ := registry.entries(name)
	for _, entry := range entries {
		if entry.listener != listener {
			continue
		}
		var err error
		if entry.raw {
			value := &RawEvent{Name: name, Payload: append(json.RawMessage(nil), (*payload)...), Meta: core.CloneMap(meta), Time: core.Now()}
			err = entry.rawCall(ctx, value)
			if err == nil {
				if !json.Valid(value.Payload) {
					return fmt.Errorf("event %s listener %s returned invalid JSON", name, listener)
				}
				*payload = value.Payload
			}
		} else {
			decoded := reflect.New(entry.payloadType)
			if err = json.Unmarshal(*payload, decoded.Interface()); err == nil {
				err = entry.call(ctx, name, decoded.Elem().Interface(), core.CloneMap(meta))
			}
			if err == nil {
				*payload, err = json.Marshal(decoded.Elem().Interface())
			}
		}
		if err != nil && entry.isolated {
			logListenerError(ctx, entry, err)
			return nil
		}
		return err
	}
	return fmt.Errorf("event %s listener %s is not registered", name, listener)
}
