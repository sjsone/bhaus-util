package inference

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestClient_Complete(t *testing.T) {
	for _, key := range []string{"test-key", ""} {
		t.Run("key="+key, func(t *testing.T) {
			messages := []Message{{Role: "system", Content: "Be brief."}, {Role: "user", Content: "Hello"}}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/custom/v1/chat/completions" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				wantAuth := ""
				if key != "" {
					wantAuth = "Bearer " + key
				}
				if got := r.Header.Get("Authorization"); got != wantAuth {
					t.Errorf("Authorization = %q, want %q", got, wantAuth)
				}
				if got := r.Header.Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q", got)
				}
				var request struct {
					Model    string    `json:"model"`
					Messages []Message `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
				}
				if request.Model != "test-model" || !reflect.DeepEqual(request.Messages, messages) {
					t.Errorf("unexpected request body: %+v", request)
				}
				io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Hi!"}},{"message":{"content":"Other"}}]}`)
			}))
			defer server.Close()
			client_configuration := ClientConfiguration{BaseURL: server.URL + "/custom/v1/", APIKey: key, Model: "test-model"}
			client := Client{ClientConfiguration: client_configuration, HTTPClient: server.Client()}
			got, err := client.Complete(context.Background(), messages)
			if err != nil || got != "Hi!" {
				t.Fatalf("Complete = %q, %v", got, err)
			}
		})
	}
}

func TestClient_CompleteErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{"API error", http.StatusUnauthorized, `{"error":{"message":"invalid API key"}}`, "HTTP 401"},
		{"rate limited", http.StatusTooManyRequests, "rate limit exceeded", "rate limit exceeded"},
		{"malformed JSON", http.StatusOK, "not JSON", "decode response"},
		{"no choices", http.StatusOK, `{"choices":[]}`, "no choices"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client_configuration := ClientConfiguration{BaseURL: server.URL, Model: "test-model"}
			client := Client{ClientConfiguration: client_configuration}
			got, err := client.Complete(context.Background(), []Message{{Role: "user", Content: "Hello"}})
			if got != "" || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Complete = %q, %v; want error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestClient_CompleteValidation(t *testing.T) {
	for _, tc := range []struct {
		name     string
		client   Client
		messages []Message
		want     string
	}{
		{"missing model", Client{}, []Message{{Role: "user", Content: "Hello"}}, "model is required"},
		{"missing messages", Client{ClientConfiguration: ClientConfiguration{Model: "test-model"}}, nil, "at least one message"},
		{"invalid URL", Client{ClientConfiguration: ClientConfiguration{BaseURL: "://invalid", Model: "test-model"}}, []Message{{Role: "user", Content: "Hello"}}, "create request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.client.Complete(context.Background(), tc.messages)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestClient_CompleteCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("canceled request reached server")
	}))
	defer server.Close()
	client := Client{ClientConfiguration: ClientConfiguration{BaseURL: server.URL, Model: "test-model"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.Complete(ctx, []Message{{Role: "user", Content: "Hello"}})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
}
