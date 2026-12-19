package lsp

import (
	"testing"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestSymbolRequestsAcrossDocumentLifecycle(t *testing.T) {
	h := NewHandler()
	t.Cleanup(h.Cache.Close)
	if _, err := h.Initialize(nil, &protocol.InitializeParams{}); err != nil {
		t.Fatal(err)
	}
	uri := protocol.DocumentUri("file:///users.bhaus")
	query := &protocol.WorkspaceSymbolParams{Query: "User"}
	document := &protocol.DocumentSymbolParams{
		TextDocument: protocol.TextDocumentIdentifier{URI: uri},
	}
	assertEmpty := func(t *testing.T) {
		t.Helper()
		symbols, err := h.WorkspaceSymbol(nil, query)
		if err != nil || len(symbols) != 0 {
			t.Fatalf("workspace symbols = %v, %v; want empty result", symbols, err)
		}
		result, err := h.TextDocumentDocumentSymbol(nil, document)
		if err != nil {
			t.Fatal(err)
		}
		if symbols, ok := result.([]protocol.DocumentSymbol); !ok || len(symbols) != 0 {
			t.Fatalf("document symbols = %#v; want empty result", result)
		}
	}
	t.Run("before opening", assertEmpty)

	didOpen(t, h, string(uri), "VERSION 0.4\nSTRUCT User:\n    PUBLIC id: Integer\n")
	symbols, err := h.WorkspaceSymbol(nil, query)
	if err != nil || len(symbols) != 2 || symbols[0].Name != "User" || symbols[0].Location.URI != uri {
		t.Fatalf("workspace symbols after opening = %v, %v; want User and its id member", symbols, err)
	}
	result, err := h.TextDocumentDocumentSymbol(nil, document)
	if err != nil {
		t.Fatal(err)
	}
	documentSymbols, ok := result.([]protocol.DocumentSymbol)
	if !ok || len(documentSymbols) != 2 || documentSymbols[1].Name != "User" {
		t.Fatalf("document symbols after opening = %#v; want VERSION and User", result)
	}

	didClose(t, h, string(uri))
	t.Run("after closing", assertEmpty)
}
