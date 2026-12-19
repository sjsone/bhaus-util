package lsp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/sjsone/bhaus-util/pkg/util"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestEncodedURIsShareDependenciesBuffersAndWatchEvents(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b%#ü")
	depPath := filepath.Join(dir, "dep.bhaus")
	writeIncludeFixture(t, depPath, "VERSION 0.4\nEXTERN Dependency\n")
	dep := util.PathToURI(depPath)
	root := util.PathToURI(filepath.Join(dir, "root.bhaus"))
	// An equivalent spelling must remain visible to the client while all storage, lookups and disk dependencies use one canonical URI.
	clientRoot := strings.Replace(root, "file:///", "file://localhost/", 1)
	h := NewHandler()
	defer h.Cache.Close()
	publications := make(map[string][]protocol.Diagnostic)
	ctx := &glsp.Context{Notify: func(_ string, params any) {
		p := params.(protocol.PublishDiagnosticsParams)
		publications[p.URI] = p.Diagnostics
	}}
	if err := h.TextDocumentDidOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: clientRoot, Text: "VERSION 0.4\nINCLUDE dep.bhaus\nSTRUCT Root:\n    PUBLIC value: Dependency\n"},
	}); err != nil {
		t.Fatal(err)
	}
	if h.Files[dep] == nil || h.Files[root] == nil || h.Files[clientRoot] != nil {
		t.Fatalf("expected canonical document keys, got %v", h.Files)
	}
	if d, ok := publications[clientRoot]; !ok || len(d) != 0 {
		t.Fatalf("encoded INCLUDE failed or client URI lost: %+v", publications)
	}
	// Request URIs may use either equivalent spelling.
	for _, uri := range []string{root, clientRoot} {
		result, err := h.TextDocumentDefinition(nil, &protocol.DefinitionParams{
			TextDocumentPositionParams: protocol.TextDocumentPositionParams{
				TextDocument: protocol.TextDocumentIdentifier{URI: uri}, Position: protocol.Position{Line: 3, Character: 19},
			},
		})
		locations, ok := result.([]protocol.Location)
		if err != nil || !ok || len(locations) != 1 || locations[0].URI != dep {
			t.Fatalf("definition through %q: %+v, %v", uri, result, err)
		}
	}
	clientDep := strings.Replace(dep, "dep.bhaus", "%64ep.bhaus", 1)
	didOpen(t, h, clientDep, "VERSION 0.4\nEXTERN Unsaved\n")
	assertSymbolPresent(t, h, "Unsaved", true)
	assertSymbolPresent(t, h, "Dependency", false)
	workspace, err := h.WorkspaceSymbol(nil, &protocol.WorkspaceSymbolParams{Query: "Unsaved"})
	if err != nil || len(workspace) != 1 || workspace[0].Location.URI != clientDep {
		t.Fatalf("workspace symbol lost editor URI: %+v, %v", workspace, err)
	}
	writeIncludeFixture(t, depPath, "VERSION 0.4\nEXTERN NewSaved\n")
	watch := func() {
		t.Helper()
		if err := h.WorkspaceDidChangeWatchedFiles(ctx, &protocol.DidChangeWatchedFilesParams{
			Changes: []protocol.FileEvent{{URI: dep, Type: protocol.FileChangeTypeChanged}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	watch()
	assertSymbolPresent(t, h, "Unsaved", true)
	if h.Files[clientDep] != nil || len(h.Files) != 2 {
		t.Fatal("open dependency duplicated")
	}
	// Closing via its canonical spelling reloads saved content for the root.
	clear(publications)
	if err := h.TextDocumentDidClose(ctx, &protocol.DidCloseTextDocumentParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: dep},
	}); err != nil {
		t.Fatal(err)
	}
	if cleared, ok := publications[clientDep]; !ok || cleared == nil || len(cleared) != 0 {
		t.Fatalf("close failed to clear the original editor URI: %+v", publications)
	}
	assertSymbolPresent(t, h, "NewSaved", true)
	writeIncludeFixture(t, depPath, "VERSION 0.4\nEXTERN Dependency\n")
	watch()
	if len(publications[clientRoot]) != 0 {
		t.Fatalf("watch failed to clear diagnostics: %+v", publications[clientRoot])
	}
	if lint.HasError(lint.Check(h.Files, root)) {
		t.Fatal("encoded fileset differs from CLI lint")
	}
}

func TestNonFileBufferHasNoDiskIncludes(t *testing.T) {
	h := NewHandler()
	defer h.Cache.Close()
	didOpen(t, h, "untitled:model", "VERSION 0.4\nINCLUDE *.bhaus\nSTRUCT Model:\n    PUBLIC value: String\n")
	if len(h.Files) != 1 {
		t.Fatalf("non-file buffer loaded disk dependencies: %v", h.Files)
	}
	for _, d := range lint.Check(h.Files, "untitled:model") {
		if d.Rule == "unmatched-include" {
			t.Fatalf("non-file buffer received filesystem diagnostic: %+v", d)
		}
	}
}
