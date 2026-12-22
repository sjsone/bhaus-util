package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/inference"
)

func importOutputEvents(files ...importer.GeneratedFile) iter.Seq2[importer.Event, error] {
	return func(yield func(importer.Event, error) bool) {
		for _, file := range files {
			if !yield(importer.Event{File: &file}, nil) {
				return
			}
		}
	}
}

func TestImportOutputWritesBeforeNextYieldAndResolvesCycles(t *testing.T) {
	out := t.TempDir()
	first := importer.GeneratedFile{Path: "a.bhaus", Content: "VERSION 0.4\nINCLUDE b.bhaus\nSTRUCT A:\n    PUBLIC other: ?B\n"}
	second := importer.GeneratedFile{Path: "b.bhaus", Content: "VERSION 0.4\nINCLUDE a.bhaus\nSTRUCT B:\n    PUBLIC other: ?A\n"}
	events := func(yield func(importer.Event, error) bool) {
		if !yield(importer.Event{File: &first}, nil) {
			return
		}
		if content := importTestRead(t, filepath.Join(out, first.Path)); content != first.Content {
			t.Fatal(content)
		}
		if !yield(importer.Event{File: &second}, nil) {
			return
		}
	}
	var progress bytes.Buffer
	summary, err := runImportOutput(context.Background(), events, out, io.Discard, &progress)
	if err != nil {
		t.Fatalf("%v\n%s", err, &progress)
	}
	if summary.Written != 2 || strings.Contains(progress.String(), "unresolved") {
		t.Fatal(summary, progress.String())
	}
}

func TestImportOutputRejectsLocalErrorAndKeepsCompletedFiles(t *testing.T) {
	for _, bad := range []string{"VERSION 0.4\nCLASS ??? broken\n", "VERSION 0.4\nSTRUCT Bad:\n    PUBLIC flags: Bits<0>\n"} {
		t.Run(bad, func(t *testing.T) {
			out := t.TempDir()
			destination := filepath.Join(out, "bad.bhaus")
			original := "VERSION 0.4\nSTRUCT Original:\n    PUBLIC id: Integer\n"
			importTestWrite(t, destination, original)
			resumed := false
			events := func(yield func(importer.Event, error) bool) {
				if !yield(importer.Event{File: &importer.GeneratedFile{Path: "good.bhaus", Content: "VERSION 0.4\nSTRUCT Good:\n    PUBLIC id: Integer\n"}}, nil) {
					return
				}
				if !yield(importer.Event{File: &importer.GeneratedFile{Path: "bad.bhaus", Content: bad}}, nil) {
					return
				}
				resumed = true
			}
			summary, err := runImportOutput(context.Background(), events, out, io.Discard, io.Discard)
			if err == nil || summary.Written != 1 || resumed {
				t.Fatal(summary, err, resumed)
			}
			if content := importTestRead(t, destination); content != original {
				t.Fatal("overwrote the old design")
			}
			if _, err := os.Stat(filepath.Join(out, "good.bhaus")); err != nil {
				t.Fatal(err)
			}
			temporaries, err := filepath.Glob(filepath.Join(out, ".bhaus-import-*"))
			if err != nil || len(temporaries) != 0 {
				t.Fatal(temporaries, err)
			}
		})
	}
}

func TestImportOutputCrossFileErrorsFailAfterWrites(t *testing.T) {
	out := t.TempDir()
	var diagnostics bytes.Buffer
	_, err := runImportOutput(context.Background(), importOutputEvents(importer.GeneratedFile{Path: "a.bhaus", Content: "VERSION 0.4\nINCLUDE missing.bhaus\nSTRUCT A:\n    PUBLIC other: Missing\n"}), out, io.Discard, &diagnostics)
	if err == nil || !strings.Contains(diagnostics.String(), "unmatched-include") || !strings.Contains(diagnostics.String(), "unresolved-ref") {
		t.Fatal(err, diagnostics.String())
	}
	if _, err := os.Stat(filepath.Join(out, "a.bhaus")); err != nil {
		t.Fatal(err)
	}
}

func TestImportOutputGenerationFailureKeepsEarlierFile(t *testing.T) {
	out := t.TempDir()
	failure := errors.New("generation stopped")
	events := func(yield func(importer.Event, error) bool) {
		if !yield(importer.Event{File: &importer.GeneratedFile{Path: "first.bhaus", Content: "VERSION 0.4\n"}}, nil) {
			return
		}
		yield(importer.Event{}, failure)
	}
	summary, err := runImportOutput(context.Background(), events, out, io.Discard, io.Discard)
	if !errors.Is(err, failure) || summary.Written != 1 {
		t.Fatal(summary, err)
	}
	if _, err := os.Stat(filepath.Join(out, "first.bhaus")); err != nil {
		t.Fatal(err)
	}
}

func TestImportOutputPreservesPermissions(t *testing.T) {
	out := t.TempDir()
	path := filepath.Join(out, "private.bhaus")
	importTestWrite(t, path, "VERSION 0.4\n")
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := runImportOutput(context.Background(), importOutputEvents(importer.GeneratedFile{Path: "private.bhaus", Content: "VERSION 0.4\n# refreshed\n"}), out, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
}

func TestImportOutputStopsOnCancellation(t *testing.T) {
	out := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := func(yield func(importer.Event, error) bool) {
		if !yield(importer.Event{File: &importer.GeneratedFile{Path: "first.bhaus", Content: "VERSION 0.4\n"}}, nil) {
			return
		}
		cancel()
		yield(importer.Event{File: &importer.GeneratedFile{Path: "second.bhaus", Content: "VERSION 0.4\n"}}, nil)
	}
	summary, err := runImportOutput(ctx, events, out, io.Discard, io.Discard)
	if !errors.Is(err, context.Canceled) || summary.Written != 1 {
		t.Fatal(summary, err)
	}
	if _, err := os.Stat(filepath.Join(out, "second.bhaus")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestImportOutputStdoutHasFullContextForPartialGitDesign(t *testing.T) {
	repo := importTestRepo(t)
	source := filepath.Join(repo, "model.go")
	initial := "package model\ntype User struct { ID int }\nfunc Get() User { return User{} }\n"
	importTestWrite(t, source, initial)
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	importTestWrite(t, source, strings.Replace(initial, "User{}", "User{ID:1}", 1))
	importTestGit(t, repo, "add", ".")
	stdout := captureStdout(t, func() { importTestRun(t, "go", "--git-staged", repo) })
	if !strings.Contains(stdout, "FUNCTION Model/get(): Model/User") || strings.Contains(stdout, "STRUCT Model/User") {
		t.Fatal(stdout)
	}
}

// This checks observable progress across real inference requests, not only
// iterator callbacks. Inference for B must find A already written to disk.
func TestImportWritesBeforeNextFilesInference(t *testing.T) {
	for _, language := range []string{"go", "php"} {
		for _, gitMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/git=%t", language, gitMode), func(t *testing.T) {
				out := t.TempDir()
				var mu sync.Mutex
				requests := 0
				var inferenceErr error
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var request struct {
						Messages []inference.Message `json:"messages"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Error(err)
						http.Error(w, "bad request", 400)
						return
					}
					mu.Lock()
					defer mu.Unlock()
					requests++
					if requests == 2 {
						path := "a.bhaus"
						if language == "go" {
							path = "a/a.bhaus"
						}
						content, err := os.ReadFile(filepath.Join(out, path))
						if err != nil || !strings.Contains(string(content), "> return the value") {
							inferenceErr = fmt.Errorf("first design missing before second inference: %s: %v", content, err)
						}
					}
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
				events := imp.Stream(context.Background(), sources, options)
				if gitMode {
					previous := append([]importer.SourceFile(nil), sources...)
					for i := range previous {
						previous[i].Content = strings.ReplaceAll(strings.ReplaceAll(previous[i].Content, "return 1", "return 0"), "return 2", "return 0")
					}
					events = streamGitImport(context.Background(), imp, previous, sources, options, out)
				}
				_, err = runImportOutput(context.Background(), events, out, io.Discard, io.Discard)
				if err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				defer mu.Unlock()
				if requests != 2 || inferenceErr != nil {
					t.Fatal(requests, inferenceErr)
				}
			})
		}
	}
}
