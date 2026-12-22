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

// local rules need only the current document. Context rules run after all
// generated INCLUDE targets are available, avoiding false forward references.
var local = []rule{
	ruleSyntax, ruleNaming, ruleStructure, ruleUnknownType, ruleIntentCount,
	ruleBooleanParameter, ruleAmbiguousParameters, ruleParameterCount,
	ruleRedundantUnion, ruleIntentMood, ruleDuplicateIntent, ruleDuplicateConnection,
	ruleSelfConnection, ruleDuplicateParameter, ruleBitsWidth,
}
var contextual = []rule{
	ruleUnresolved, ruleDuplicate, ruleDuplicateImplements, ruleInvalidTypeTarget,
	ruleInvalidInheritance, ruleInvalidConformance, ruleProtocolConformance,
	ruleOverride, ruleUnmatchedInclude,
}
var all = append(append([]rule(nil), local...), contextual...)

// CheckLocal validates a document without requiring referenced files to exist.
func CheckLocal(file *ast.File) []Diagnostic {
	c := &context{uri: file.URI, file: file}
	var diagnostics []Diagnostic
	for _, check := range local {
		diagnostics = append(diagnostics, check(c)...)
	}
	sortDiagnostics(diagnostics)
	return diagnostics
}

// CheckContextFiles checks references, conformance and global declarations once
// the fileset is complete. Local diagnostics have already been reported.
func CheckContextFiles(files map[string]*ast.File, targets []string) []Diagnostic {
	return checkFiles(files, targets, contextual)
}

// Check runs every rule over files and returns diagnostics for targetURI.
func Check(files map[string]*ast.File, targetURI string) []Diagnostic {
	return CheckFiles(files, []string{targetURI})
}

// CheckFiles shares semantic analysis across the selected targets. Results are sorted by URI and source position and repeated targets are checked once.
func CheckFiles(files map[string]*ast.File, targetURIs []string) []Diagnostic {
	return checkFiles(files, targetURIs, all)
}

func checkFiles(files map[string]*ast.File, targetURIs []string, checks []rule) []Diagnostic {
	table := analysis.BuildSymbolTable(files)
	refs := analysis.CollectReferences(files, table)
	seen := make(map[string]bool)
	var diagnostics []Diagnostic
	for _, uri := range targetURIs {
		if files[uri] == nil || seen[uri] {
			continue
		}
		seen[uri] = true
		diagnostics = append(diagnostics, checkFile(files, uri, table, refs, checks)...)
	}
	sortDiagnostics(diagnostics)
	return diagnostics
}

func sortDiagnostics(diagnostics []Diagnostic) {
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
}

func checkFile(files map[string]*ast.File, targetURI string, table *analysis.SymbolTable, refs []analysis.Reference, checks []rule) []Diagnostic {
	c := &context{
		uri:   targetURI,
		file:  files[targetURI],
		files: files,
		table: table,
		refs:  refs,
	}

	var diagnostics []Diagnostic
	for _, check := range checks {
		diagnostics = append(diagnostics, check(c)...)
	}
	return diagnostics
}
