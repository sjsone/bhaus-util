package language

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/inference"
)

func TestStreamStopsBeforeNextFilesInference(t *testing.T) {
	for _, language := range []string{"go", "php"} {
		t.Run(language, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"[\"return the value\"]"}}]}`))
			}))
			defer server.Close()
			sources := []importer.SourceFile{{Path: "A.php", Content: "<?php function first(): int { return 1; }"}, {Path: "B.php", Content: "<?php function second(): int { return 2; }"}}
			if language == "go" {
				sources = []importer.SourceFile{{Path: "a/a.go", Content: "package a\nfunc First() int { return 1 }"}, {Path: "b/b.go", Content: "package b\nfunc Second() int { return 2 }"}}
			}
			imp, err := importer.Get(language)
			if err != nil {
				t.Fatal(err)
			}
			options := importer.Options{IntentResolver: &importer.IntentResolver{ClientConfiguration: inference.ClientConfiguration{BaseURL: server.URL, Model: "test-model"}}}
			stream := imp.Stream(context.Background(), sources, options)
			if requests.Load() != 0 {
				t.Fatal("iterator generated eagerly")
			}
			count := 0
			for event, err := range stream {
				if err != nil {
					t.Fatal(err)
				}
				if event.File == nil || len(event.File.Sources) == 0 {
					t.Fatalf("missing file or provenance: %+v", event)
				}
				count++
				break
			}
			if requests.Load() != 1 || count != 1 {
				t.Fatal(requests.Load(), count)
			}
			if options.IntentResolver.Context != nil {
				t.Fatal("mutated the caller's resolver")
			}
		})
	}
}

func TestStreamCancellationBeforeIndexing(t *testing.T) {
	for _, language := range []string{"go", "php", "swift"} {
		t.Run(language, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			imp, err := importer.Get(language)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for event, err := range imp.Stream(ctx, nil, importer.Options{}) {
				count++
				if !errors.Is(err, context.Canceled) || event.File != nil {
					t.Fatal(event, err)
				}
			}
			if count != 1 {
				t.Fatal(count)
			}
		})
	}
}

func TestStreamCancelsInFlightInference(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"[\"return the value\"]"}}]}`))
	}))
	defer server.Close()
	options := importer.Options{IntentResolver: &importer.IntentResolver{ClientConfiguration: inference.ClientConfiguration{BaseURL: server.URL, Model: "test-model"}}}
	count := 0
	for event, err := range (phpImporter{}).Stream(ctx, []importer.SourceFile{{Path: "A.php", Content: "<?php function value(): int { return 1; }"}}, options) {
		count++
		if !errors.Is(err, context.Canceled) || event.File != nil {
			t.Fatal(event, err)
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}
