package rules

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/analysis"
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/util"
)

// ruleUnresolved flags reference sites that do not resolve to exactly one declaration. Built-in types never reach this rule.
func ruleUnresolved(c *context) []Diagnostic {
	var out []Diagnostic
	for _, reference := range c.refs {
		if reference.URI != c.uri || reference.Sym != nil {
			continue
		}
		name, count := c.resolveCount(reference)
		message := fmt.Sprintf("cannot resolve reference to %q", name)
		if count > 1 {
			message = fmt.Sprintf("reference to %q is ambiguous (%d declarations)", name, count)
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: reference.Span, Severity: Error,
			Rule: "unresolved-ref", Message: message,
		})
	}
	return out
}

func (c *context) resolveCount(reference analysis.Reference) (string, int) {
	switch node := reference.Site.(type) {
	case *ast.NamedType:
		return c.countName(node.Name)
	case *ast.QualifiedName:
		return c.countName(node)
	case *ast.C4Path:
		path := node.String()
		if _, ok := c.table.LookupC4(path); ok {
			return path, 1
		}
		return path, 0
	}
	return "", 0
}

func (c *context) countName(name *ast.QualifiedName) (string, int) {
	path := name.String()
	if name.IsPath() {
		if _, ok := c.table.LookupFull(path); ok {
			return path, 1
		}
		return path, 0
	}
	return path, len(c.table.LookupSimple(path))
}

// ruleDuplicate flags declarations whose full name occurs more than once in the loaded fileset. VERSION is per-file metadata and is excluded.
func ruleDuplicate(c *context) []Diagnostic {
	var out []Diagnostic
	for _, symbol := range c.table.SymbolsForURI(c.uri) {
		if symbol.Kind == analysis.KindVersion {
			continue
		}
		all := c.table.LookupAllFull(symbol.FullName)
		if len(all) < 2 {
			continue
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: symbol.Span, Severity: Error, Rule: "duplicate-decl",
			Message: fmt.Sprintf("%s %q is declared %d times%s", symbol.Kind, symbol.FullName, len(all), otherLocations(all, symbol)),
		})
	}
	return out
}

func otherLocations(all []analysis.Symbol, self analysis.Symbol) string {
	seen := make(map[string]bool)
	var files []string
	sameFile := false
	for _, symbol := range all {
		if symbol.Decl == self.Decl {
			continue
		}
		if symbol.URI == self.URI {
			sameFile = true
			continue
		}
		base := filepath.Base(util.URIToPath(symbol.URI))
		if !seen[base] {
			seen[base] = true
			files = append(files, base)
		}
	}
	if len(files) > 0 {
		return " (also in " + strings.Join(files, ", ") + ")"
	}
	if sameFile {
		return " (declared more than once in this file)"
	}
	return ""
}

func ruleInvalidTypeTarget(c *context) []Diagnostic {
	var out []Diagnostic
	for _, reference := range c.refs {
		if reference.URI != c.uri || reference.Kind != analysis.RefType || reference.Sym == nil {
			continue
		}
		switch reference.Sym.Kind {
		case analysis.KindClass, analysis.KindStruct, analysis.KindProtocol, analysis.KindExtern, analysis.KindEnum:
			continue
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: reference.Span, Severity: Error, Rule: "invalid-type-target",
			Message: fmt.Sprintf("%q resolves to a %s, which cannot be used as a type", reference.Sym.FullName, reference.Sym.Kind),
		})
	}
	return out
}

func (c *context) referenceAt(site ast.Node, kind analysis.RefKind) *analysis.Reference {
	for i := range c.refs {
		if c.refs[i].Site == site && c.refs[i].Kind == kind {
			return &c.refs[i]
		}
	}
	return nil
}
