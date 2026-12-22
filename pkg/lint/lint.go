// Package lint runs shared BHaus diagnostic rules for the CLI and language server over parsed files.
//
// The package depends only on pkg/ast, pkg/parser (via loader) and pkg/analysis. It never imports glsp or pkg/lsp. It does not render output. Spans stay 0-based. Consumers format them: the CLI converts to 1-based text/JSON and the LSP converts to protocol ranges.
package lint

import (
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/lint/rules"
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

// Diagnostic is a single problem found in a document. Span is 0-based; this matches the rest of the AST. Consumers convert it for display.
type Diagnostic struct {
	URI      string
	Span     ast.Span
	Severity Severity
	Rule     string
	Message  string
}

// Check runs every rule over files. It returns the diagnostics anchored in targetURI, sorted by (line, column). References resolve against the entire fileset so a type declared in an included file still resolves. Check reports only problems located in targetURI; included files serve as context, not as targets.
//
// If targetURI is not present in files, Check returns nil.
func Check(files map[string]*ast.File, targetURI string) []Diagnostic {
	return CheckFiles(files, []string{targetURI})
}

// CheckFiles runs every rule for the selected targets, sharing one symbol table and reference set across the entire fileset. Diagnostics are sorted by URI, line and column. Repeated targets are checked once; unknown targets are skipped.
func CheckFiles(files map[string]*ast.File, targetURIs []string) []Diagnostic {
	return convertDiagnostics(rules.CheckFiles(files, targetURIs))
}

// CheckLocal runs rules which are independent of INCLUDE targets and symbols in
// other documents. It is suitable for validating streamed output before writing.
func CheckLocal(file *ast.File) []Diagnostic { return convertDiagnostics(rules.CheckLocal(file)) }

// CheckContextFiles runs the remaining rules after the whole fileset is present.
func CheckContextFiles(files map[string]*ast.File, targets []string) []Diagnostic {
	return convertDiagnostics(rules.CheckContextFiles(files, targets))
}

func convertDiagnostics(results []rules.Diagnostic) []Diagnostic {
	if results == nil {
		return nil
	}
	diagnostics := make([]Diagnostic, len(results))
	for i, result := range results {
		severity := Error
		if result.Severity == rules.Warning {
			severity = Warning
		}
		diagnostics[i] = Diagnostic{
			URI: result.URI, Span: result.Span, Severity: severity,
			Rule: result.Rule, Message: result.Message,
		}
	}
	return diagnostics
}

// HasError reports whether any diagnostic is error-severity. Consumers use it to decide process exit codes.
func HasError(diags []Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == Error {
			return true
		}
	}
	return false
}
