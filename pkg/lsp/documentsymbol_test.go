package lsp

import (
	"testing"

	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestDocumentSymbolDeclarationAndSelectionRanges(t *testing.T) {
	const source = `VERSION 0.4
STRUCT Root:
    PUBLIC value: String
CLASS Worker:
    PUBLIC run(value: Root): Boolean
        > return the result
PROTOCOL Runner:
    PUBLIC run(value: Root): Boolean
FUNCTION Root/create(): Root
    > create the root
SYSTEM App:
    CONTAINER Backend:
        COMPONENT Service:
            CONNECTION => App.Backend
`
	h := NewHandler()
	defer h.Cache.Close()
	const uri = "file:///symbols.bhaus"
	didOpen(t, h, uri, source)
	if errors := h.Files[uri].Errors; len(errors) != 0 {
		t.Fatalf("invalid fixture: %+v", errors)
	}
	result, err := h.TextDocumentDocumentSymbol(nil, &protocol.DocumentSymbolParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}})
	if err != nil {
		t.Fatal(err)
	}
	symbols := result.([]protocol.DocumentSymbol)
	rng := func(sl, sc, el, ec uint32) protocol.Range {
		return protocol.Range{Start: protocol.Position{Line: sl, Character: sc}, End: protocol.Position{Line: el, Character: ec}}
	}
	want := map[string]struct{ full, selection protocol.Range }{
		"Root":                {rng(1, 0, 2, 24), rng(1, 7, 1, 11)},
		"Root/value":          {rng(2, 4, 2, 24), rng(2, 11, 2, 16)},
		"Worker":              {rng(3, 0, 5, 27), rng(3, 6, 3, 12)},
		"Worker/run":          {rng(4, 4, 5, 27), rng(4, 11, 4, 14)},
		"Runner":              {rng(6, 0, 7, 36), rng(6, 9, 6, 15)},
		"Runner/run":          {rng(7, 4, 7, 36), rng(7, 11, 7, 14)},
		"create":              {rng(8, 0, 9, 21), rng(8, 9, 8, 20)},
		"App":                 {rng(10, 0, 13, 37), rng(10, 7, 10, 10)},
		"App/Backend":         {rng(11, 4, 13, 37), rng(11, 14, 11, 21)},
		"App/Backend/Service": {rng(12, 8, 13, 37), rng(12, 18, 12, 25)},
	}
	before := func(a, b protocol.Position) bool {
		return a.Line < b.Line || a.Line == b.Line && a.Character <= b.Character
	}
	contains := func(outer, inner protocol.Range) bool {
		return before(outer.Start, inner.Start) && before(inner.End, outer.End)
	}
	var check func([]protocol.DocumentSymbol, string, *protocol.Range)
	check = func(items []protocol.DocumentSymbol, prefix string, parent *protocol.Range) {
		for _, sym := range items {
			key := prefix + sym.Name
			if expected, ok := want[key]; ok {
				if sym.Range != expected.full || sym.SelectionRange != expected.selection {
					t.Errorf("%s: range %+v, selection %+v; want %+v", key, sym.Range, sym.SelectionRange, expected)
				}
				delete(want, key)
			} else if sym.Name != "VERSION" {
				t.Errorf("unexpected symbol %s", key)
			}
			if !contains(sym.Range, sym.SelectionRange) {
				t.Errorf("%s selection outside declaration", key)
			}
			if parent != nil && !contains(*parent, sym.Range) {
				t.Errorf("%s outside parent", key)
			}
			check(sym.Children, key+"/", &sym.Range)
		}
	}
	check(symbols, "", nil)
	if len(want) != 0 {
		t.Fatalf("missing or incorrectly nested symbols: %+v", want)
	}
	// Navigation must continue selecting only the name.
	worker, _ := h.Table.LookupFull("Worker")
	if got := symbolToLocation(worker).Range; got != rng(3, 6, 3, 12) {
		t.Fatalf("definition range changed: %+v", got)
	}
}
