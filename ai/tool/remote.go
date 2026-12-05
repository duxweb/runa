package tool

import (
	"context"
	"encoding/json"
	"fmt"

	jsonschemavalidator "github.com/santhosh-tekuri/jsonschema/v6"
)

// Remote binds an explicitly described tool to a remote or frontend handler.
// Inputs are validated locally before crossing the transport boundary.
type Remote struct {
	Info
	Handler func(context.Context, json.RawMessage) (json.RawMessage, error)
}

func (remote Remote) compile() (Info, error) {
	info := remote.Info
	if !namePattern.MatchString(info.Name) || info.Description == "" || info.Permission == "" || remote.Handler == nil || info.InputSchema == nil {
		return Info{}, ErrInvalidDefinition
	}
	if info.Risk == "" {
		info.Risk = Read
	}
	if info.Risk != Read && info.Risk != Write && info.Risk != Destructive {
		return Info{}, ErrInvalidDefinition
	}
	encoded, err := json.Marshal(info.InputSchema)
	if err != nil {
		return Info{}, err
	}
	var document any
	if err := json.Unmarshal(encoded, &document); err != nil {
		return Info{}, err
	}
	info.inputSchemaMap, _ = document.(map[string]any)
	compiler := jsonschemavalidator.NewCompiler()
	address := "urn:runa:tool:" + info.Name + ":input"
	if err := compiler.AddResource(address, document); err != nil {
		return Info{}, err
	}
	validator, err := compiler.Compile(address)
	if err != nil {
		return Info{}, err
	}
	info.invoke = func(ctx context.Context, data json.RawMessage) (json.RawMessage, error) {
		var value any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, err
		}
		if err := validator.Validate(value); err != nil {
			return nil, fmt.Errorf("tool %s input validation: %w", info.Name, err)
		}
		result, err := remote.Handler(ctx, data)
		if err == nil && !json.Valid(result) {
			return nil, fmt.Errorf("tool %s returned invalid JSON", info.Name)
		}
		return result, err
	}
	return info, nil
}
