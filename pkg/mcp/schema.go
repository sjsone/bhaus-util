package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"

	"github.com/google/jsonschema-go/jsonschema"
	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
)

func editSchema() *jsonschema.Schema {
	one := 1
	minimum := 1.0
	truth := any(true)
	text := &jsonschema.Schema{Type: "string", MinLength: &one}
	number := &jsonschema.Schema{Type: "integer", Minimum: &minimum}
	return &jsonschema.Schema{Type: "object", MinProperties: &one, MaxProperties: &one,
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
		Properties: map[string]*jsonschema.Schema{
			"set":    {Type: "array", MinItems: &one, Items: text},
			"append": {Type: "array", MinItems: &one, Items: text},
			"replace": {Type: "object", Required: []string{"number", "text"},
				Properties:           map[string]*jsonschema.Schema{"number": number, "text": text},
				AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}}},
			"remove": number,
			"clear":  {Type: "boolean", Const: &truth},
		}}
}

func register[In, Out any](server *protocol.Server, service *toolService, name, description string, readOnly bool, call func(*toolService, In) any) error {
	input, err := jsonschema.For[In](&jsonschema.ForOptions{TypeSchemas: map[reflect.Type]*jsonschema.Schema{
		reflect.TypeFor[tools.IntentEdit](): editSchema(),
	}})
	if err != nil {
		return err
	}
	for _, name := range []string{"path", "target", "expectedRevision"} {
		if property := input.Properties[name]; property != nil {
			minLength := 1
			property.MinLength = &minLength
		}
	}
	if input.Properties["expectedRevision"] != nil {
		input.Properties["expectedRevision"].Pattern = "^sha256:[0-9a-f]{64}$"
	}
	if input.Properties["limit"] != nil {
		minimum, maximum := 1.0, 1000.0
		input.Properties["limit"] = &jsonschema.Schema{Types: []string{"integer", "null"}, Minimum: &minimum, Maximum: &maximum}
	}
	success, err := jsonschema.For[Out](nil)
	if err != nil {
		return err
	}
	failed, err := jsonschema.For[tools.Failure](nil)
	if err != nil {
		return err
	}
	output := &jsonschema.Schema{Type: "object", AnyOf: []*jsonschema.Schema{success, failed}, Defs: map[string]*jsonschema.Schema{}}
	for _, branch := range output.AnyOf {
		for name, schema := range branch.Defs {
			output.Defs[name] = schema
		}
		branch.Defs = nil
	}
	inputValidator, err := input.Resolve(nil)
	if err != nil {
		return err
	}
	outputValidator, err := output.Resolve(nil)
	if err != nil {
		return err
	}
	destructive, openWorld := !readOnly, false
	server.AddTool(&protocol.Tool{
		Name:         name,
		Description:  description,
		InputSchema:  input,
		OutputSchema: output,
		Annotations: &protocol.ToolAnnotations{
			ReadOnlyHint:    readOnly,
			DestructiveHint: &destructive,
			OpenWorldHint:   &openWorld,
			IdempotentHint:  true,
		},
	},
		func(ctx context.Context, request *protocol.CallToolRequest) (*protocol.CallToolResult, error) {
			var raw any
			var input In
			var result any
			if err := json.Unmarshal(request.Params.Arguments, &raw); err != nil {
				result = failure("invalid_request", "invalid JSON arguments: %v", err)
			} else if err := inputValidator.Validate(raw); err != nil {
				result = failure("invalid_request", "%v", err)
			} else if err := json.Unmarshal(request.Params.Arguments, &input); err != nil {
				result = failure("invalid_request", "%v", err)
			} else {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				result = call(service.withContext(ctx), input)
			}
			data, err := json.Marshal(result)
			if err != nil {
				return nil, err
			}
			var decoded any
			if err := json.Unmarshal(data, &decoded); err != nil {
				return nil, err
			}
			if err := outputValidator.Validate(decoded); err != nil {
				return nil, fmt.Errorf("invalid %s result: %w", name, err)
			}
			_, isError := result.(*tools.Failure)
			return &protocol.CallToolResult{IsError: isError, StructuredContent: json.RawMessage(data),
				Content: []protocol.Content{&protocol.TextContent{Text: string(data)}}}, nil
		})
	return nil
}
