package lsp

import (
	"github.com/sjsone/bhaus-util/pkg/analysis"
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/util"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// TextDocumentDocumentSymbol handles the textDocument/documentSymbol request.
func (h *Handler) TextDocumentDocumentSymbol(context *glsp.Context, params *protocol.DocumentSymbolParams) (any, error) {
	uri := util.CanonicalURI(string(params.TextDocument.URI))
	logger.Infof("documentSymbol: %s", uri)

	symbols := h.Table.SymbolsForURI(uri)
	if len(symbols) == 0 {
		logger.Debugf("documentSymbol: no symbols for %s", uri)
		return []protocol.DocumentSymbol{}, nil
	}

	result := buildDocumentSymbols(symbols)
	logger.Infof("documentSymbol: %s -> %d top-level symbol(s)", uri, len(result))
	return result, nil
}

func buildDocumentSymbols(symbols []analysis.Symbol) []protocol.DocumentSymbol {
	var result []protocol.DocumentSymbol
	nested := make(map[ast.Node]bool)
	for _, sym := range symbols {
		for _, child := range findMemberSymbols(sym, symbols) {
			nested[child.Decl] = true
		}
	}

	for _, sym := range symbols {
		if nested[sym.Decl] {
			continue
		}
		ds := symbolToDocumentSymbol(sym, symbols)
		result = append(result, ds)
	}
	return result
}

func symbolToDocumentSymbol(sym analysis.Symbol, allSymbols []analysis.Symbol) protocol.DocumentSymbol {
	kind := toLSPKind(sym.Kind)
	children := findMemberSymbols(sym, allSymbols)

	var childrenDS []protocol.DocumentSymbol
	for _, c := range children {
		childrenDS = append(childrenDS, symbolToDocumentSymbol(c, allSymbols))
	}
	declarationSpan := sym.Span
	if sym.Decl != nil {
		declarationSpan = ast.SpanOf(sym.Decl)
	}

	return protocol.DocumentSymbol{
		Name:           sym.Name,
		Kind:           kind,
		Range:          spanToRange(declarationSpan),
		SelectionRange: spanToRange(sym.Span),
		Children:       childrenDS,
	}
}

func findMemberSymbols(sym analysis.Symbol, allSymbols []analysis.Symbol) []analysis.Symbol {
	var result []analysis.Symbol
	// AST ownership keeps top-level qualified declarations separate and nests C4 elements, whose names use dots rather than slashes.
	children := make(map[ast.Node]bool)
	switch decl := sym.Decl.(type) {
	case *ast.EnumDecl:
		for _, c := range decl.Cases {
			children[c] = true
		}
	case *ast.ClassDecl:
		for _, member := range decl.Members {
			children[member] = true
		}
	case *ast.StructDecl:
		for _, member := range decl.Members {
			children[member] = true
		}
	case *ast.ProtocolDecl:
		for _, member := range decl.Members {
			children[member] = true
		}
	case *ast.SystemDecl:
		for _, container := range decl.Containers {
			children[container] = true
		}
	case *ast.ContainerDecl:
		for _, component := range decl.Components {
			children[component] = true
		}
	}
	for _, s := range allSymbols {
		if children[s.Decl] {
			result = append(result, s)
		}
	}
	return result
}

func spanToRange(sp ast.Span) protocol.Range {
	return protocol.Range{
		Start: protocol.Position{Line: sp.Start.Line, Character: sp.Start.Column},
		End:   protocol.Position{Line: sp.End.Line, Character: sp.End.Column},
	}
}

func toLSPKind(k analysis.Kind) protocol.SymbolKind {
	switch k {
	case analysis.KindEnum:
		return protocol.SymbolKindEnum
	case analysis.KindEnumCase:
		return protocol.SymbolKindEnumMember
	case analysis.KindClass:
		return protocol.SymbolKindClass
	case analysis.KindStruct:
		return protocol.SymbolKindStruct
	case analysis.KindProtocol:
		return protocol.SymbolKindInterface
	case analysis.KindMethod:
		return protocol.SymbolKindMethod
	case analysis.KindFunction:
		return protocol.SymbolKindFunction
	case analysis.KindProperty:
		return protocol.SymbolKindProperty
	case analysis.KindSystem:
		return protocol.SymbolKindNamespace
	case analysis.KindContainer:
		return protocol.SymbolKindConstant
	case analysis.KindComponent:
		return protocol.SymbolKindProperty
	case analysis.KindConnection:
		return protocol.SymbolKindOperator
	}
	return protocol.SymbolKindVariable
}
