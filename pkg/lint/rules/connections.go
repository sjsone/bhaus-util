package rules

import (
	"fmt"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

type semanticConnection struct {
	source string
	target string
	arrow  ast.ConnectionArrow
	span   ast.Span
}

func connections(file *ast.File) []semanticConnection {
	var out []semanticConnection
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.ConnectionDecl:
			out = append(out, semanticConnection{declaration.Source.String(), declaration.Target.String(), declaration.Arrow, declaration.Span()})
		case *ast.SystemDecl:
			appendShorthand := func(source string, shorthand *ast.ConnectionShorthand) {
				out = append(out, semanticConnection{source, shorthand.Target.String(), ast.ArrowUnidirectional, shorthand.Span()})
			}
			for _, shorthand := range declaration.Connections {
				appendShorthand(declaration.Name.Name, shorthand)
			}
			for _, container := range declaration.Containers {
				containerPath := declaration.Name.Name + "." + container.Name.Name
				for _, shorthand := range container.Connections {
					appendShorthand(containerPath, shorthand)
				}
				for _, component := range container.Components {
					componentPath := containerPath + "." + component.Name.Name
					for _, shorthand := range component.Connections {
						appendShorthand(componentPath, shorthand)
					}
				}
			}
		}
	}
	return out
}

func (connection semanticConnection) key() string {
	source, target := connection.source, connection.target
	if connection.arrow == ast.ArrowBidirectional && target < source {
		source, target = target, source
	}
	return source + "\x00" + connection.arrow.String() + "\x00" + target
}

func ruleDuplicateConnection(c *context) []Diagnostic {
	var out []Diagnostic
	seen := make(map[string]bool)
	for _, connection := range connections(c.file) {
		key := connection.key()
		if seen[key] {
			out = append(out, Diagnostic{
				URI: c.uri, Span: connection.span, Severity: Warning, Rule: "duplicate-connection",
				Message: fmt.Sprintf("connection from %q to %q is declared more than once", connection.source, connection.target),
			})
		}
		seen[key] = true
	}
	return out
}

func ruleSelfConnection(c *context) []Diagnostic {
	var out []Diagnostic
	for _, connection := range connections(c.file) {
		if connection.source == connection.target {
			out = append(out, Diagnostic{
				URI: c.uri, Span: connection.span, Severity: Warning, Rule: "self-connection",
				Message: fmt.Sprintf("connection %q has the same source and target", connection.source),
			})
		}
	}
	return out
}
