package importer

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sjsone/bhaus-util/pkg/inference"
)

type intentRoundTripper func(*http.Request) (*http.Response, error)

func (f intentRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestIntentResolverDisablesThinkingAndUsesTenSecondDeadline(t *testing.T) {
	previous := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = previous })
	http.DefaultClient = &http.Client{Transport: intentRoundTripper(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if remaining := time.Until(deadline); !ok || remaining < 9*time.Second || remaining > 10*time.Second {
			t.Errorf("expected a ten-second deadline, got %v (present: %v)", remaining, ok)
		}
		var body struct {
			ReasoningEffort string `json:"reasoning_effort"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.ReasoningEffort != "none" {
			t.Errorf("reasoning_effort = %q, want none", body.ReasoningEffort)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"choices":[{"message":{"content":"[\"return the name\"]"}}]}`)), Header: make(http.Header)}, nil
	})}
	resolver := IntentResolver{ClientConfiguration: inference.ClientConfiguration{BaseURL: "http://example.test/v1", Model: "test-model"}}
	source := "return $this->name;"
	intents, err := resolver.Resolve(&source)
	if err != nil {
		t.Fatal(err)
	}
	if len(intents) != 1 || intents[0] != "return the name" {
		t.Fatalf("unexpected intents: %q", intents)
	}
}
