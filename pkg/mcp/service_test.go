package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/sjsone/bhaus-util/internal/document"
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
)

const testDesign = `VERSION 0.4
INCLUDE user.bhaus

# Repository docs
CLASS Domain/Repository:
    PUBLIC name: String
    PUBLIC find(id: Integer): ?User
        # Lookup
        > return the user with the given id
        # Failure
        > return null when no user matches

PROTOCOL Reader:
    PUBLIC read(): String

FUNCTION Domain/lookup(): ?User
    > return the current user
`

func fixture(t *testing.T) (*Server, string) {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, root, "model.bhaus", testDesign)
	writeFixture(t, root, "user.bhaus", "VERSION 0.4\nSTRUCT User:\n    PUBLIC id: Integer\n")
	server, err := NewServer(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	return server, root
}

func writeFixture(t *testing.T, root, path, text string) {
	t.Helper()
	path = filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
		t.Fatal(err)
	}
}

func pointer[T any](value T) *T {
	return &value
}

func result[T any](t *testing.T, value any) T {
	t.Helper()
	if problem, ok := value.(*tools.Failure); ok {
		t.Fatalf("tool failed: %+v", problem)
	}
	got, ok := value.(T)
	if !ok {
		t.Fatalf("unexpected result %T", value)
	}
	return got
}

func expectFailure(t *testing.T, value any, code string) *tools.Failure {
	t.Helper()
	problem, ok := value.(*tools.Failure)
	if !ok || problem.Code != code {
		t.Fatalf("got %#v, want failure %s", value, code)
	}
	return problem
}

func TestReadPreviewAndApply(t *testing.T) {
	server, root := fixture(t)
	read := result[tools.IntentList](t, server.tools.GetIntents(tools.TargetRequest{Path: "model.bhaus", Target: "Domain/Repository/find"}))
	if read.Revision != revision([]byte(testDesign)) || len(read.Intents) != 2 || read.Intents[1].Number != 2 {
		t.Fatalf("unexpected read: %+v", read)
	}
	if read.Target.Signature != "PUBLIC find(id: Integer): ?User" || read.Target.Location.Line != 7 {
		t.Fatalf("unexpected target: %+v", read.Target)
	}
	request := tools.IntentEditRequest{Path: "model.bhaus", Target: read.Target.Name, ExpectedRevision: read.Revision,
		Operation: tools.IntentEdit{Replace: &tools.IntentReplacement{Number: 2, Text: "return null when the user is inactive"}}}
	preview := result[tools.IntentEditPreview](t, server.tools.PreviewIntentEdit(request))
	if !strings.Contains(preview.Diff, "+        > return null when the user is inactive") || preview.BaseRevision == preview.ProposedRevision {
		t.Fatalf("unexpected preview: %+v", preview)
	}
	unchanged, _ := os.ReadFile(filepath.Join(root, "model.bhaus"))
	if string(unchanged) != testDesign {
		t.Fatal("preview wrote the file")
	}
	applied := result[tools.IntentEditResult](t, server.tools.EditIntents(request))
	if !applied.Changed || applied.Revision != preview.ProposedRevision || !reflect.DeepEqual(applied.Intents, preview.After) {
		t.Fatalf("apply disagrees with preview: %+v", applied)
	}
	content, _ := os.ReadFile(filepath.Join(root, "model.bhaus"))
	for _, text := range []string{"# Repository docs", "# Lookup", "# Failure"} {
		if !strings.Contains(string(content), text) {
			t.Fatalf("lost comment %q", text)
		}
	}
	// AST JSON excludes source positions: compare everything except edited intents.
	var shapes []string
	for _, source := range []string{testDesign, string(content)} {
		doc, err := document.Parse("model.bhaus", source)
		if err != nil {
			t.Fatal(err)
		}
		node, _ := doc.IntentTarget(request.Target)
		node.(*ast.MethodMember).Intents = nil
		data, _ := json.Marshal(doc.File())
		shapes = append(shapes, string(data))
	}
	if shapes[0] != shapes[1] {
		t.Fatal("edit changed other AST content")
	}
	info, _ := os.Stat(filepath.Join(root, "model.bhaus"))
	if info.Mode().Perm() != 0o640 {
		t.Fatal("file permissions changed")
	}
	expectFailure(t, server.tools.EditIntents(request), "revision_conflict")
	request.ExpectedRevision = applied.Revision
	noop := result[tools.IntentEditResult](t, server.tools.EditIntents(request))
	if noop.Changed || noop.Revision != applied.Revision {
		t.Fatalf("identical edit was not a no-op: %+v", noop)
	}
	dep, _ := os.ReadFile(filepath.Join(root, "user.bhaus"))
	if string(dep) != "VERSION 0.4\nSTRUCT User:\n    PUBLIC id: Integer\n" {
		t.Fatal("INCLUDE target changed")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 2 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestIntentOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   tools.IntentEdit
		want []string
	}{
		{"set", tools.IntentEdit{Set: pointer([]string{"return an active user", "record access"})}, []string{"return an active user", "record access"}},
		{"append", tools.IntentEdit{Append: pointer([]string{"record access"})}, []string{"return the user with the given id", "return null when no user matches", "record access"}},
		{"remove", tools.IntentEdit{Remove: pointer(1)}, []string{"return null when no user matches"}},
		{"clear", tools.IntentEdit{Clear: pointer(true)}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, _ := fixture(t)
			got := result[tools.IntentEditResult](t, server.tools.EditIntents(tools.IntentEditRequest{Path: "model.bhaus", Target: "Domain/Repository/find", ExpectedRevision: revision([]byte(testDesign)), Operation: tc.op}))
			texts := make([]string, len(got.Intents))
			for i, intent := range got.Intents {
				texts[i] = intent.Text
				if intent.Number != i+1 {
					t.Fatal("incorrect intent numbering")
				}
			}
			if !reflect.DeepEqual(texts, tc.want) {
				t.Fatalf("got %q, want %q", texts, tc.want)
			}
		})
	}
}

func TestInvalidEditsNeverWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   tools.IntentEdit
		code string
	}{
		{"empty", tools.IntentEdit{}, "invalid_request"},
		{"mixed", tools.IntentEdit{Set: pointer([]string{"do work"}), Clear: pointer(true)}, "invalid_request"},
		{"empty set", tools.IntentEdit{Set: pointer([]string{})}, "invalid_request"},
		{"empty append", tools.IntentEdit{Append: pointer([]string{})}, "invalid_request"},
		{"false clear", tools.IntentEdit{Clear: pointer(false)}, "invalid_request"},
		{"blank", tools.IntentEdit{Set: pointer([]string{" "})}, "invalid_intent"},
		{"multiline", tools.IntentEdit{Append: pointer([]string{"do work\nCLASS Injected:"})}, "invalid_intent"},
		{"marker", tools.IntentEdit{Set: pointer([]string{"> do work"})}, "invalid_intent"},
		{"zero", tools.IntentEdit{Remove: pointer(0)}, "invalid_intent_number"},
		{"range", tools.IntentEdit{Replace: &tools.IntentReplacement{Number: 3, Text: "do work"}}, "invalid_intent_number"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, root := fixture(t)
			request := tools.IntentEditRequest{Path: "model.bhaus", Target: "Domain/Repository/find", ExpectedRevision: revision([]byte(testDesign)), Operation: tc.op}
			expectFailure(t, server.tools.PreviewIntentEdit(request), tc.code)
			expectFailure(t, server.tools.EditIntents(request), tc.code)
			data, _ := os.ReadFile(filepath.Join(root, "model.bhaus"))
			if string(data) != testDesign {
				t.Fatal("invalid edit changed file")
			}
		})
	}
}

func TestTargetsPaginationAmbiguityAndStaleCursors(t *testing.T) {
	server, root := fixture(t)
	writeFixture(t, root, "model.bhaus", testDesign+"\nFUNCTION Domain/lookup(id: Integer): ?User\n")
	request := tools.ListTargetsRequest{Path: "model.bhaus", Limit: pointer(1)}
	var all []tools.Target
	var firstCursor *string
	for {
		page := result[tools.TargetList](t, server.tools.ListTargets(request))
		all = append(all, page.Targets...)
		if firstCursor == nil {
			firstCursor = page.NextCursor
		}
		if page.NextCursor == nil {
			break
		}
		request.Cursor = page.NextCursor
	}
	if len(all) != 4 || all[0].Name != "Domain/Repository/find" || all[1].Name != "Reader/read" || !all[2].Ambiguous || !all[3].Ambiguous {
		t.Fatalf("unexpected targets: %+v", all)
	}
	expectFailure(t, server.tools.GetIntents(tools.TargetRequest{Path: "model.bhaus", Target: "Domain/lookup"}), "ambiguous_target")
	expectFailure(t, server.tools.GetIntents(tools.TargetRequest{Path: "model.bhaus", Target: "Domain/Repository/name"}), "target_not_found")
	expectFailure(t, server.tools.ListTargets(tools.ListTargetsRequest{Path: "model.bhaus", Limit: pointer(0)}), "invalid_request")
	expectFailure(t, server.tools.ListTargets(tools.ListTargetsRequest{Path: "user.bhaus", Cursor: firstCursor}), "invalid_cursor")
	writeFixture(t, root, "model.bhaus", testDesign)
	expectFailure(t, server.tools.ListTargets(tools.ListTargetsRequest{Path: "model.bhaus", Cursor: firstCursor}), "invalid_cursor")
}

func TestConcurrentAppendAndCancellation(t *testing.T) {
	server, root := fixture(t)
	request := tools.IntentEditRequest{Path: "model.bhaus", Target: "Domain/Repository/find", ExpectedRevision: revision([]byte(testDesign)), Operation: tools.IntentEdit{Append: pointer([]string{"record access"})}}
	const callers = 8
	start := make(chan struct{})
	results := make(chan any, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() { <-start; results <- server.tools.EditIntents(request) })
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for value := range results {
		if _, ok := value.(tools.IntentEditResult); ok {
			successes++
		} else {
			expectFailure(t, value, "revision_conflict")
		}
	}
	if successes != 1 {
		t.Fatalf("got %d successful appends", successes)
	}
	data, _ := os.ReadFile(filepath.Join(root, "model.bhaus"))
	if strings.Count(string(data), "> record access") != 1 {
		t.Fatal("append applied more than once")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request.ExpectedRevision = revision(data)
	expectFailure(t, server.tools.(*toolService).withContext(ctx).EditIntents(request), "write_failed")
	after, _ := os.ReadFile(filepath.Join(root, "model.bhaus"))
	if string(data) != string(after) {
		t.Fatal("cancelled edit wrote file")
	}
}

func TestAtomicReplacementRechecksAndCleansUp(t *testing.T) {
	server, root := fixture(t)
	writeFixture(t, root, "model.bhaus", testDesign+"\n# External edit\n")
	expectFailure(t, server.fs.atomicReplace(context.Background(), "model.bhaus", revision([]byte(testDesign)), []byte("VERSION 0.4\n")), "revision_conflict")
	data, _ := os.ReadFile(filepath.Join(root, "model.bhaus"))
	if !strings.Contains(string(data), "# External edit") {
		t.Fatal("overwrote intervening edit")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 2 {
		t.Fatal("temporary file leaked")
	}
}
