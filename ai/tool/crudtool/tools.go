// Package crudtool explicitly exposes selected CRUD routes as permissioned tools.
package crudtool

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"

	"github.com/duxweb/runa/ai/tool"
	"github.com/duxweb/runa/auth"
	"github.com/duxweb/runa/crud"
	"github.com/duxweb/runa/resource"
	"github.com/duxweb/runa/route"
)

type Input struct {
	ID    string            `json:"id,omitempty"`
	Query map[string]string `json:"query,omitempty"`
	Data  map[string]any    `json:"data,omitempty"`
}

// Tools creates adapters only for explicitly selected, registered actions.
// Calls execute the original route, including its middleware and validation.
func Tools(res *resource.Resource, actions ...crud.Action) ([]tool.Define[Input, json.RawMessage], error) {
	if res == nil || res.RouteGroup() == nil {
		return nil, errors.New("crudtool: resource is required")
	}
	registry := res.RouteGroup().Registry()
	definitions := make([]tool.Define[Input, json.RawMessage], 0, len(actions))
	seen := map[crud.Action]bool{}
	for _, action := range actions {
		if seen[action] {
			return nil, errors.New("crudtool: duplicate action")
		}
		seen[action] = true
		var selected *route.Route
		for _, candidate := range registry.Routes() {
			if candidate.RouteName == res.Permission(string(action)) {
				selected = candidate
				break
			}
		}
		if selected == nil {
			return nil, fmt.Errorf("crudtool: action %s is not registered", action)
		}
		risk := tool.Write
		switch action {
		case crud.ListAction, crud.ShowAction:
			risk = tool.Read
		case crud.DeleteAction, crud.DestroyAction:
			risk = tool.Destructive
		case crud.CreateAction, crud.EditAction, crud.StoreAction, crud.RestoreAction:
		default:
			return nil, fmt.Errorf("crudtool: action %s requires a dedicated tool", action)
		}
		description := selected.SummaryText
		if description == "" {
			description = string(action) + " " + res.NameValue()
		}
		item := selected
		definitions = append(definitions, tool.Define[Input, json.RawMessage]{
			Name: item.RouteName, Description: description, Permission: item.RouteName, Risk: risk,
			Handler: func(ctx context.Context, input Input) (json.RawMessage, error) {
				if auth.InfoFromContext(ctx) == nil {
					return nil, errors.New("crudtool: authenticated context is required")
				}
				path := item.Path
				if strings.Contains(path, "{") {
					if input.ID == "" || input.ID == "." || input.ID == ".." || strings.ContainsAny(input.ID, "/\\") {
						return nil, errors.New("crudtool: a valid record identifier is required")
					}
					start, end := strings.Index(path, "{"), strings.Index(path, "}")
					if end < start || strings.Contains(path[end+1:], "{") {
						return nil, errors.New("crudtool: action requires a dedicated parameter adapter")
					}
					path = path[:start] + url.PathEscape(input.ID) + path[end+1:]
				}
				query := url.Values{}
				for key, value := range input.Query {
					query.Set(key, value)
				}
				if len(query) > 0 {
					path += "?" + query.Encode()
				}
				var bodyReader io.Reader
				if input.Data != nil {
					body, err := json.Marshal(input.Data)
					if err != nil {
						return nil, err
					}
					bodyReader = bytes.NewReader(body)
				}
				request := httptest.NewRequest(item.Method, path, bodyReader).WithContext(ctx)
				if input.Data != nil {
					request.Header.Set("Content-Type", "application/json")
				}
				response := httptest.NewRecorder()
				handler, err := registry.Build()
				if err != nil {
					return nil, err
				}
				handler.ServeHTTP(response, request)
				if response.Code < 200 || response.Code >= 300 {
					return nil, fmt.Errorf("crudtool: %s returned HTTP %d: %s", item.RouteName, response.Code, response.Body.String())
				}
				result := json.RawMessage(response.Body.Bytes())
				if !json.Valid(result) {
					return nil, errors.New("crudtool: route did not return JSON")
				}
				return result, nil
			},
		})
	}
	return definitions, nil
}
