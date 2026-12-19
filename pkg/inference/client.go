// Package inference provides a small OpenAI-compatible chat completions client.
package inference

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message is a text message with a role such as system, user or assistant.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ResponseFormat requests a constrained response from a compatible chat API. Schema must be a JSON Schema object when Type is "json_schema".
type ResponseFormat struct {
	Type       string          `json:"type"`
	JSONSchema json.RawMessage `json:"json_schema,omitempty"`
}

type ClientConfiguration struct {
	// BaseURL includes the API prefix, such as http://localhost:8000/v1.
	BaseURL string
	// APIKey is optional for servers that do not require authentication.
	APIKey string
	Model  string
}

// Client calls an OpenAI-compatible API. Set Model before calling Complete. Configure the client before sharing it between goroutines.
type Client struct {
	ClientConfiguration
	// HTTPClient defaults to a client with a one-minute timeout.
	HTTPClient *http.Client
	// ResponseFormat optionally constrains the assistant response.
	ResponseFormat *ResponseFormat
	// ReasoningEffort optionally controls thinking (use "none" to disable thinking).
	ReasoningEffort string
}

// Complete sends the messages and returns the first assistant response.
func (c *Client) Complete(ctx context.Context, messages []Message) (string, error) {
	if strings.TrimSpace(c.Model) == "" {
		return "", errors.New("inference: model is required")
	}
	if len(messages) == 0 {
		return "", errors.New("inference: at least one message is required")
	}
	baseURL := strings.TrimRight(c.BaseURL, "/")
	if baseURL == "" {
		return "", errors.New("inference: baseURL cannot be empty")
	}
	body, err := json.Marshal(struct {
		Model           string          `json:"model"`
		Messages        []Message       `json:"messages"`
		ResponseFormat  *ResponseFormat `json:"response_format,omitempty"`
		ReasoningEffort string          `json:"reasoning_effort,omitempty"`
	}{Model: c.Model, Messages: messages, ResponseFormat: c.ResponseFormat, ReasoningEffort: c.ReasoningEffort})
	if err != nil {
		return "", fmt.Errorf("inference: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("inference: create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	client := c.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("inference: send request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, err := io.ReadAll(io.LimitReader(resp.Body, 8192))
		if err != nil {
			return "", fmt.Errorf("inference: HTTP %d: read error response: %w", resp.StatusCode, err)
		}
		return "", fmt.Errorf("inference: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}
	var result struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("inference: decode response: %w", err)
	}
	if len(result.Choices) == 0 {
		return "", errors.New("inference: response contains no choices")
	}
	return result.Choices[0].Message.Content, nil
}
