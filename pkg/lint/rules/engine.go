// Package rules contains the individual BHaus lint rules and their shared semantic context. The parent lint package is the stable public facade used by the CLI and language server.
package rules

import (
	"sort"

	"github.com/sjsone/bhaus-util/pkg/analysis"
	"github.com/sjsone/bhaus-util/pkg/ast"
)

// Severity classifies a diagnostic. Errors fail a lint run; warnings do not.
type Severity int

const (
	Error Severity = iota
	Warning
)

func (s Severity) String() string {
	if s == Warning {
		return "warning"
	}
	return "error"
}

// Diagnostic is a single problem found in a document. Span is 0-based.
type Diagnostic struct {
	URI      string
	Span     ast.Span
	Severity Severity
	Rule     string
	Message  string
}

// context is the shared state each rule reads: the target file plus semantic analysis built over the whole fileset.
type context struct {
	uri   string
	file  *ast.File
	files map[string]*ast.File
	table *analysis.SymbolTable
	refs  []analysis.Reference
}

type rule func(*context) []Diagnostic

// all is ordered for maintainability; Check sorts the resulting diagnostics by source position before returning them.
var all = []rule{
	ruleSyntax,
	ruleUnresolved,
	ruleDuplicate,
	ruleNaming,
	ruleStructure,
	ruleUnknownType,
	ruleIntentCount,
	ruleBooleanParameter,
	ruleAmbiguousParameters,
	ruleParameterCount,
	ruleDuplicateImplements,
	ruleRedundantUnion,
	ruleIntentMood,
	ruleDuplicateIntent,
	ruleDuplicateConnection,
	ruleSelfConnection,
	ruleDuplicateParameter,
	ruleInvalidTypeTarget,
	ruleInvalidInheritance,
	ruleInvalidConformance,
	ruleProtocolConformance,
	ruleOverride,
	ruleBitsWidth,
	ruleUnmatchedInclude,
}

// Check runs every rule over files and returns diagnostics for targetURI.
func Check(files map[string]*ast.File, targetURI string) []Diagnostic {
	return CheckFiles(files, []string{targetURI})
}

// CheckFiles shares semantic analysis across the selected targets. Results are sorted by URI and source position and repeated targets are checked once.
func CheckFiles(files map[string]*ast.File, targetURIs []string) []Diagnostic {
	table := analysis.BuildSymbolTable(files)
	refs := analysis.CollectReferences(files, table)
	seen := make(map[string]bool)
	var diagnostics []Diagnostic
	for _, uri := range targetURIs {
		if files[uri] == nil || seen[uri] {
			continue
		}
		seen[uri] = true
		diagnostics = append(diagnostics, checkFile(files, uri, table, refs)...)
	}
	sort.SliceStable(diagnostics, func(i, j int) bool {
		a, b := diagnostics[i], diagnostics[j]
		if a.URI != b.URI {
			return a.URI < b.URI
		}
		if a.Span.Start.Line != b.Span.Start.Line {
			return a.Span.Start.Line < b.Span.Start.Line
		}
		return a.Span.Start.Column < b.Span.Start.Column
	})
	return diagnostics
}

func checkFile(files map[string]*ast.File, targetURI string, table *analysis.SymbolTable, refs []analysis.Reference) []Diagnostic {
	c := &context{
		uri:   targetURI,
		file:  files[targetURI],
		files: files,
		table: table,
		refs:  refs,
	}

	var diagnostics []Diagnostic
	for _, check := range all {
		diagnostics = append(diagnostics, check(c)...)
	}
	return diagnostics
}
