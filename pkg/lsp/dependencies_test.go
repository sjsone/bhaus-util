package lsp

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func writeIncludeFixture(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return "file://" + path
}

func assertSymbolPresent(t *testing.T, h *Handler, name string, want bool) {
	t.Helper()
	if got := len(h.Table.Lookup(name)) > 0; got != want {
		t.Fatalf("symbol %q present = %t, want %t", name, got, want)
	}
}

func TestIncludesReleaseUnreachableCyclesAndKeepSharedDependencies(t *testing.T) {
	dir := t.TempDir()
	a := writeIncludeFixture(t, filepath.Join(dir, "a.bhaus"), "VERSION 0.4\nINCLUDE b.bhaus\nEXTERN A\n")
	b := writeIncludeFixture(t, filepath.Join(dir, "b.bhaus"), "VERSION 0.4\nINCLUDE a.bhaus\nEXTERN B\n")
	root1, root2 := "file://"+filepath.Join(dir, "one.bhaus"), "file://"+filepath.Join(dir, "two.bhaus")
	h := NewHandler()
	defer h.Cache.Close()
	didOpen(t, h, root1, "VERSION 0.4\nINCLUDE a.bhaus\n")
	didOpen(t, h, root2, "VERSION 0.4\nINCLUDE b.bhaus\n")
	didClose(t, h, root1)
	assertSymbolPresent(t, h, "A", true)
	assertSymbolPresent(t, h, "B", true)

	// Removing the final INCLUDE must collect the entire unreachable cycle.
	h.didChangeWhole(t, root2, "VERSION 0.4\n")
	for _, uri := range []string{a, b} {
		if h.Files[uri] != nil {
			t.Fatalf("unreachable dependency %s retained", uri)
		}
	}
	assertSymbolPresent(t, h, "A", false)
	assertSymbolPresent(t, h, "B", false)
	// Closing the final root with a reachable cycle must collect it too.
	h.didChangeWhole(t, root2, "VERSION 0.4\nINCLUDE a.bhaus\n")
	didClose(t, h, root2)
	if len(h.Files) != 0 || len(h.Documents) != 0 {
		t.Fatalf("files retained without open buffers: %d ASTs, %d documents", len(h.Files), len(h.Documents))
	}
}

func TestWatchedIncludesRefreshSymbolsAndDependentDiagnostics(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "deps"), 0o755); err != nil {
		t.Fatal(err)
	}
	root := "file://" + filepath.Join(dir, "model.bhaus")
	depPath := filepath.Join(dir, "deps", "base.bhaus")
	dep := "file://" + depPath
	h := NewHandler()
	defer h.Cache.Close()
	publications := make(map[string][]protocol.Diagnostic)
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			p := params.(protocol.PublishDiagnosticsParams)
			publications[string(p.URI)] = p.Diagnostics
		}
	}}
	assertUnresolved := func(want bool) {
		t.Helper()
		diags, published := publications[root]
		if !published {
			t.Fatal("dependent diagnostics were not republished")
		}
		found := false
		for _, d := range diags {
			if d.Code != nil && d.Code.Value == "unresolved-ref" {
				found = true
			}
		}
		if found != want {
			t.Fatalf("unresolved-ref = %t, want %t; diagnostics: %+v", found, want, diags)
		}
	}
	watch := func(kind protocol.UInteger) {
		t.Helper()
		clear(publications)
		if err := h.WorkspaceDidChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
			Changes: []protocol.FileEvent{{URI: dep, Type: kind}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.TextDocumentDidOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: root, Text: "VERSION 0.4\nINCLUDE deps/*\nSTRUCT Model:\n    PUBLIC base: Base\n"},
	}); err != nil {
		t.Fatal(err)
	}
	assertUnresolved(true)

	writeIncludeFixture(t, depPath, "VERSION 0.4\nEXTERN Base\n")
	watch(protocol.FileChangeTypeCreated)
	assertUnresolved(false)
	assertSymbolPresent(t, h, "Base", true)

	leaf := writeIncludeFixture(t, filepath.Join(dir, "leaf.bhaus"), "VERSION 0.4\nEXTERN Leaf\n")
	writeIncludeFixture(t, depPath, "VERSION 0.4\nINCLUDE ../leaf.bhaus\nEXTERN Renamed\n")
	watch(protocol.FileChangeTypeChanged)
	assertUnresolved(true)
	assertSymbolPresent(t, h, "Base", false)
	assertSymbolPresent(t, h, "Renamed", true)
	assertSymbolPresent(t, h, "Leaf", true)
	if err := os.Remove(depPath); err != nil {
		t.Fatal(err)
	}
	watch(protocol.FileChangeTypeDeleted)
	assertUnresolved(true)
	assertSymbolPresent(t, h, "Renamed", false)
	if h.Files[leaf] != nil {
		t.Fatal("deleted dependency's INCLUDE target was retained")
	}
}

func TestIncludesPreserveOpenBuffersAndReloadOnClose(t *testing.T) {
	dir := t.TempDir()
	depPath := filepath.Join(dir, "base.bhaus")
	dep := writeIncludeFixture(t, depPath, "VERSION 0.4\nEXTERN Saved\n")
	root := "file://" + filepath.Join(dir, "model.bhaus")
	h := NewHandler()
	defer h.Cache.Close()
	didOpen(t, h, root, "VERSION 0.4\nINCLUDE base.bhaus\n")
	didOpen(t, h, dep, "VERSION 0.4\nEXTERN Unsaved\n")
	writeIncludeFixture(t, depPath, "VERSION 0.4\nEXTERN NewSaved\n")
	if err := h.WorkspaceDidChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: dep, Type: protocol.FileChangeTypeChanged}},
	}); err != nil {
		t.Fatal(err)
	}
	assertSymbolPresent(t, h, "Unsaved", true)
	assertSymbolPresent(t, h, "NewSaved", false)

	var closedDiagnostics []protocol.Diagnostic
	if err := h.TextDocumentDidClose(capturePublish(&closedDiagnostics), &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: dep},
	}); err != nil {
		t.Fatal(err)
	}
	assertSymbolPresent(t, h, "Unsaved", false)
	assertSymbolPresent(t, h, "NewSaved", true)
	if closedDiagnostics == nil || len(closedDiagnostics) != 0 {
		t.Fatalf("closed buffer diagnostics were not cleared: %+v", closedDiagnostics)
	}

	didOpen(t, h, dep, "VERSION 0.4\nEXTERN Unsaved\n")
	if err := os.Remove(depPath); err != nil {
		t.Fatal(err)
	}
	if err := h.WorkspaceDidChangeWatchedFiles(nil, &protocol.DidChangeWatchedFilesParams{
		Changes: []protocol.FileEvent{{URI: dep, Type: protocol.FileChangeTypeDeleted}},
	}); err != nil {
		t.Fatal(err)
	}
	assertSymbolPresent(t, h, "Unsaved", true)
	didClose(t, h, dep)
	assertSymbolPresent(t, h, "Unsaved", false)
	if h.Files[dep] != nil {
		t.Fatal("deleted dependency retained after its buffer closed")
	}
}

func TestOpenIncludeEditsRepublishDependentDiagnostics(t *testing.T) {
	dir := t.TempDir()
	dep := writeIncludeFixture(t, filepath.Join(dir, "base.bhaus"), "VERSION 0.4\nEXTERN Base\n")
	root := "file://" + filepath.Join(dir, "model.bhaus")
	h := NewHandler()
	defer h.Cache.Close()
	didOpen(t, h, root, "VERSION 0.4\nINCLUDE base.bhaus\nSTRUCT Model:\n    PUBLIC base: Base\n")
	didOpen(t, h, dep, "VERSION 0.4\nEXTERN Base\n")
	var rootDiagnostics []protocol.Diagnostic
	ctx := &glsp.Context{Notify: func(method string, params any) {
		if method == protocol.ServerTextDocumentPublishDiagnostics {
			p := params.(protocol.PublishDiagnosticsParams)
			if string(p.URI) == root {
				rootDiagnostics = p.Diagnostics
			}
		}
	}}
	if err := h.TextDocumentDidChange(ctx, &protocol.DidChangeTextDocumentParams{
		TextDocument:   protocol.VersionedTextDocumentIdentifier{TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: dep}},
		ContentChanges: []any{protocol.TextDocumentContentChangeEventWhole{Text: "VERSION 0.4\nEXTERN Renamed\n"}},
	}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range rootDiagnostics {
		if d.Code != nil && d.Code.Value == "unresolved-ref" {
			found = true
		}
	}
	if !found {
		t.Fatalf("editing INCLUDE target did not publish dependent error: %+v", rootDiagnostics)
	}
	rootDiagnostics = nil
	if err := h.TextDocumentDidClose(ctx, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: dep},
	}); err != nil {
		t.Fatal(err)
	}
	if rootDiagnostics == nil || len(rootDiagnostics) != 0 {
		t.Fatalf("reloading saved INCLUDE did not clear dependent error: %+v", rootDiagnostics)
	}
}

func TestInitializeRegistersFileWatchesWhenSupported(t *testing.T) {
	for _, capability := range []string{`{}`, `{"workspace":{"didChangeWatchedFiles":{"dynamicRegistration":false}}}`, `{"workspace":{"didChangeWatchedFiles":{"dynamicRegistration":true}}}`} {
		t.Run(capability, func(t *testing.T) {
			h := NewHandler()
			defer h.Cache.Close()
			var params protocol.InitializeParams
			if err := json.Unmarshal([]byte(`{"capabilities":`+capability+`}`), &params); err != nil {
				t.Fatal(err)
			}
			if _, err := h.Initialize(nil, &params); err != nil {
				t.Fatal(err)
			}
			calls := 0
			ctx := &glsp.Context{Call: func(method string, params, result any) {
				calls++
				p := params.(protocol.RegistrationParams)
				if method != protocol.ServerClientRegisterCapability || len(p.Registrations) != 1 || p.Registrations[0].Method != protocol.MethodWorkspaceDidChangeWatchedFiles {
					t.Fatalf("unexpected registration: %s %+v", method, p)
				}
				options := p.Registrations[0].RegisterOptions.(protocol.DidChangeWatchedFilesRegistrationOptions)
				if len(options.Watchers) != 1 || options.Watchers[0].GlobPattern != "**/*.bhaus" || options.Watchers[0].Kind != nil {
					t.Fatalf("unexpected watchers: %+v", options.Watchers)
				}
			}}
			if err := h.Initialized(ctx, &protocol.InitializedParams{}); err != nil {
				t.Fatal(err)
			}
			wantCalls := 0
			if capability == `{"workspace":{"didChangeWatchedFiles":{"dynamicRegistration":true}}}` {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatalf("registration calls = %d, want %d", calls, wantCalls)
			}
		})
	}
}
