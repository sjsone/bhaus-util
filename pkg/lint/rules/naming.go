package rules

import (
	"fmt"
	"unicode"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

// ruleNaming enforces casing conventions for declarations and callable names.
func ruleNaming(c *context) []Diagnostic {
	var out []Diagnostic
	upper := func(name string, span ast.Span, kind string) {
		if diagnostic := wantCase(name, span, kind, true); diagnostic != nil {
			diagnostic.URI = c.uri
			out = append(out, *diagnostic)
		}
	}
	lower := func(name string, span ast.Span, kind string) {
		if diagnostic := wantCase(name, span, kind, false); diagnostic != nil {
			diagnostic.URI = c.uri
			out = append(out, *diagnostic)
		}
	}

	for _, declaration := range c.file.Decls {
		switch declaration := declaration.(type) {
		case *ast.EnumDecl:
			upper(declaration.Name.Simple(), ast.SpanOf(declaration.Name), "enum")
			for _, c := range declaration.Cases {
				lower(c.Name.Name, ast.SpanOf(c.Name), "enum case")
			}
		case *ast.ClassDecl:
			upper(declaration.Name.Simple(), ast.SpanOf(declaration.Name), "class")
			for _, member := range declaration.Members {
				if method, ok := member.(*ast.MethodMember); ok {
					lower(method.Name.Name, ast.SpanOf(method.Name), "method")
				}
			}
		case *ast.StructDecl:
			upper(declaration.Name.Simple(), ast.SpanOf(declaration.Name), "struct")
			for _, member := range declaration.Members {
				if method, ok := member.(*ast.MethodMember); ok {
					lower(method.Name.Name, ast.SpanOf(method.Name), "method")
				}
			}
		case *ast.ProtocolDecl:
			upper(declaration.Name.Simple(), ast.SpanOf(declaration.Name), "protocol")
			for _, member := range declaration.Members {
				if method, ok := member.(*ast.MethodMember); ok {
					lower(method.Name.Name, ast.SpanOf(method.Name), "method")
				}
			}
		case *ast.FunctionDecl:
			lower(declaration.Name.Simple(), ast.SpanOf(declaration.Name), "function")
		case *ast.SystemDecl:
			upper(declaration.Name.Name, ast.SpanOf(declaration.Name), "system")
			for _, container := range declaration.Containers {
				upper(container.Name.Name, ast.SpanOf(container.Name), "container")
				for _, component := range container.Components {
					upper(component.Name.Name, ast.SpanOf(component.Name), "component")
				}
			}
		}
	}
	return out
}

func wantCase(name string, span ast.Span, kind string, wantUpper bool) *Diagnostic {
	if name == "" {
		return nil
	}
	first := []rune(name)[0]
	if !unicode.IsLetter(first) {
		return nil
	}
	if wantUpper && !unicode.IsUpper(first) {
		return &Diagnostic{
			Span: span, Severity: Warning, Rule: "naming",
			Message: fmt.Sprintf("%s name %q should start with an uppercase letter", kind, name),
		}
	}
	if !wantUpper && !unicode.IsLower(first) {
		return &Diagnostic{
			Span: span, Severity: Warning, Rule: "naming",
			Message: fmt.Sprintf("%s name %q should start with a lowercase letter", kind, name),
		}
	}
	return nil
}
