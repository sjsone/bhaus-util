package lsp

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/analysis"
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/parser"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestEnumSymbolsAndNavigation(t *testing.T) {
	uri := "file:///enum.bhaus"
	f, err := parser.Parse(uri, "VERSION 0.4\nENUM Domain/Status:\n    CASE pending\n    CASE complete\nSTRUCT Order:\n    PUBLIC status: Domain/Status\n")
	if err != nil || len(f.Errors) > 0 {
		t.Fatalf("parse: %v %+v", err, f)
	}
	table := analysis.BuildSymbolTable(map[string]*ast.File{uri: f})
	sym, ok := table.LookupFull("Domain/Status")
	if !ok {
		t.Fatal("enum missing")
	}
	children := findMemberSymbols(sym, table.All())
	if len(children) != 2 {
		t.Fatalf("case children: %+v", children)
	}
	if toLSPKind(sym.Kind) != protocol.SymbolKindEnum || toLSPKind(children[0].Kind) != protocol.SymbolKindEnumMember {
		t.Fatal("incorrect enum symbol kinds")
	}
	definitions := analysis.DefinitionsAt(f, uri, 5, 26, table)
	if len(definitions) != 1 || definitions[0].Decl != sym.Decl {
		t.Fatalf("type definition: %+v", definitions)
	}
	caseSym, ok := analysis.HoverSymbol(f, uri, 2, 11, table)
	if !ok || caseSym.Kind != analysis.KindEnumCase {
		t.Fatalf("case hover: %+v, %v", caseSym, ok)
	}
	if !strings.Contains(hoverMarkdown(sym), "CASE pending") {
		t.Fatal("hover omits cases")
	}
	inside, kind, _ := detectContainerFromPath(ast.PathTo(f, 2, 11), 2)
	if !inside || kind != "enum" {
		t.Fatalf("enum completion context: %v %s", inside, kind)
	}
}

func TestEnumCaseCompletion(t *testing.T) {
	h := NewHandler()
	uri := protocol.DocumentUri("file:///enum.bhaus")
	source := "VERSION 0.4\nENUM Status:\n    CASE pending\n    "
	h.Documents[string(uri)] = source
	f, err := h.Cache.Parse(string(uri), source)
	if err != nil {
		t.Fatal(err)
	}
	h.Files[string(uri)] = f
	h.Table = analysis.BuildSymbolTable(h.Files)
	result, err := h.TextDocumentCompletion(nil, &protocol.CompletionParams{TextDocumentPositionParams: protocol.TextDocumentPositionParams{TextDocument: protocol.TextDocumentIdentifier{URI: uri}, Position: protocol.Position{Line: 3, Character: 4}}})
	if err != nil {
		t.Fatal(err)
	}
	items := result.([]protocol.CompletionItem)
	if len(items) != 1 || items[0].Label != "CASE" {
		t.Fatalf("enum completion: %+v", items)
	}
}
