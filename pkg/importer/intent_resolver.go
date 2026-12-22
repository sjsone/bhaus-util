package importer

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/sjsone/bhaus-util/pkg/inference"
)

type ResolvedFunctionalIntent struct {
	Text string
}

//go:embed intent_prompt.md
var DefaultPrompt string

type IntentResolver struct {
	ClientConfiguration inference.ClientConfiguration
	Context             context.Context
}

func (ir *IntentResolver) Resolve(function *string) ([]string, error) {
	c := inference.Client{
		ClientConfiguration: ir.ClientConfiguration,
		HTTPClient:          http.DefaultClient,
		ReasoningEffort:     "none",
		ResponseFormat: &inference.ResponseFormat{
			Type:       "json_schema",
			JSONSchema: json.RawMessage(`{"name":"intents","strict":true,"schema":{"type":"array","items":{"type":"string"}}}`),
		},
	}

	messages := []inference.Message{
		{
			Role:    "system",
			Content: DefaultPrompt,
		},
		{
			Role:    "user",
			Content: *function,
		},
	}

	ctx := ir.Context
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	str, err := c.Complete(ctx, messages)

	if err != nil {
		return nil, err
	}

	var intents []string
	if err := json.Unmarshal([]byte(str), &intents); err != nil {
		return nil, fmt.Errorf("decode intent array: %w", err)
	}
	return intents, nil

}
