package rules

import (
	"fmt"
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/syntax"
	"github.com/sjsone/bhaus-util/pkg/syntax/keyword"
)

// ruleSyntax surfaces tree-sitter parse errors already collected on the file.
func ruleSyntax(c *context) []Diagnostic {
	var out []Diagnostic
	for _, e := range c.file.Errors {
		severity := Error
		if e.Severity == "Warning" {
			severity = Warning
		}
		message := e.Message
		if message == "" {
			message = "syntax error"
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: e.Span, Severity: severity,
			Rule: "syntax", Message: message,
		})
	}
	return out
}

// ruleStructure checks that VERSION is present and is the first declaration.
func ruleStructure(c *context) []Diagnostic {
	versionIndex := -1
	for i, declaration := range c.file.Decls {
		if _, ok := declaration.(*ast.VersionDecl); ok {
			versionIndex = i
			break
		}
	}

	if versionIndex == -1 {
		span := ast.Span{}
		if len(c.file.Decls) > 0 {
			span = ast.SpanOf(c.file.Decls[0])
		}
		return []Diagnostic{{
			URI: c.uri, Span: span, Severity: Warning, Rule: "structure",
			Message: "missing " + keyword.Version + " declaration",
		}}
	}
	var out []Diagnostic
	if versionIndex != 0 {
		out = append(out, Diagnostic{
			URI: c.uri, Span: ast.SpanOf(c.file.Decls[versionIndex]), Severity: Warning, Rule: "structure",
			Message: keyword.Version + " should be the first declaration",
		})
	}
	version := c.file.Decls[versionIndex].(*ast.VersionDecl)
	if version.Version != syntax.CurrentVersion {
		out = append(out, Diagnostic{URI: c.uri, Span: version.Span(), Severity: Error, Rule: "version", Message: fmt.Sprintf("unsupported language version %s; expected %s", version.Version, syntax.CurrentVersion)})
	}
	return out
}
