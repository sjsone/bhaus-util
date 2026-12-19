package rules

import (
	"fmt"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

const (
	manyIntentsThreshold    = 5
	tooManyIntentsThreshold = 10
)

func eachCallable(file *ast.File, visit func(kind, name string, params []*ast.Parameter, intents []*ast.FunctionalIntent, span ast.Span)) {
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FunctionDecl:
			visit("function", node.Name.String(), node.Params, node.Intents, node.Span())
		case *ast.MethodMember:
			visit("method", node.Name.Name, node.Params, node.Intents, node.Span())
		}
		return true
	})
}

func ruleIntentCount(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(kind, name string, _ []*ast.Parameter, intents []*ast.FunctionalIntent, span ast.Span) {
		count := len(intents)
		if count < manyIntentsThreshold {
			return
		}
		severity := Warning
		message := fmt.Sprintf("%s %q has a lot of functional intents (%d), which may indicate the %s is too large.\nMove some intents into one or more additional %ss", kind, name, count, kind, kind)
		if count >= tooManyIntentsThreshold {
			severity = Error
			message = fmt.Sprintf("%s %q has too many functional intents (%d), indicating the %s is too large.\nMove some intents into one or more additional %ss", kind, name, count, kind, kind)
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: span, Severity: severity,
			Rule: "intent-count", Message: message,
		})
	})
	return out
}

func ruleBooleanParameter(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(kind, name string, params []*ast.Parameter, _ []*ast.FunctionalIntent, _ ast.Span) {
		if len(params) != 1 || !isBooleanType(params[0].Type) {
			return
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: params[0].Span(), Severity: Warning, Rule: "boolean-parameter",
			Message: fmt.Sprintf("%s %q has a single Boolean parameter; consider two explicitly named operations", kind, name),
		})
	})
	return out
}

func isBooleanType(typeRef ast.TypeRef) bool {
	simple, ok := typeRef.(*ast.SimpleType)
	return ok && simple.Name == "Boolean"
}

func ruleAmbiguousParameters(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(kind, name string, params []*ast.Parameter, _ []*ast.FunctionalIntent, _ ast.Span) {
		seen := make(map[string]bool)
		for _, parameter := range params {
			if parameter.Name != nil {
				continue
			}
			typeName := typeKey(parameter.Type)
			if seen[typeName] {
				out = append(out, Diagnostic{
					URI: c.uri, Span: parameter.Span(), Severity: Warning, Rule: "ambiguous-parameters",
					Message: fmt.Sprintf("%s %q repeats unnamed parameter type %s; add names to distinguish their roles", kind, name, typeName),
				})
			}
			seen[typeName] = true
		}
	})
	return out
}

func ruleParameterCount(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(kind, name string, params []*ast.Parameter, _ []*ast.FunctionalIntent, span ast.Span) {
		if len(params) < 5 {
			return
		}
		out = append(out, Diagnostic{
			URI: c.uri, Span: span, Severity: Warning, Rule: "parameter-count",
			Message: fmt.Sprintf("%s %q has %d parameters; consider introducing a request or configuration type", kind, name, len(params)),
		})
	})
	return out
}

func ruleDuplicateParameter(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(kind, name string, params []*ast.Parameter, _ []*ast.FunctionalIntent, _ ast.Span) {
		seen := make(map[string]bool)
		for _, parameter := range params {
			if parameter.Name == nil {
				continue
			}
			parameterName := parameter.Name.Name
			if seen[parameterName] {
				out = append(out, Diagnostic{
					URI: c.uri, Span: parameter.Name.Span(), Severity: Error, Rule: "duplicate-parameter",
					Message: fmt.Sprintf("%s %q declares parameter %q more than once", kind, name, parameterName),
				})
			}
			seen[parameterName] = true
		}
	})
	return out
}

func ruleIntentMood(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(_, _ string, _ []*ast.Parameter, intents []*ast.FunctionalIntent, _ ast.Span) {
		for _, intent := range intents {
			if clearlyNonImperative(intent.Text) {
				out = append(out, Diagnostic{
					URI: c.uri, Span: intent.Span(), Severity: Warning, Rule: "intent-mood",
					Message: "functional intent should use the imperative mood",
				})
			}
		}
	})
	return out
}

// clearlyNonImperative deliberately recognizes only strong signals.
func clearlyNonImperative(text string) bool {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(text)))
	if len(words) == 0 {
		return false
	}
	first := strings.Trim(words[0], ".,:;!?")
	thirdPerson := map[string]bool{
		"adds": true, "builds": true, "calculates": true, "checks": true,
		"converts": true, "creates": true, "deletes": true, "ensures": true,
		"finds": true, "gets": true, "handles": true, "loads": true,
		"parses": true, "processes": true, "reads": true, "removes": true,
		"returns": true, "saves": true, "sends": true, "sets": true,
		"updates": true, "validates": true, "verifies": true, "writes": true,
	}
	if thirdPerson[first] {
		return true
	}
	return (first == "it" || first == "this") && len(words) > 1 && thirdPerson[strings.Trim(words[1], ".,:;!?")]
}

func ruleDuplicateIntent(c *context) []Diagnostic {
	var out []Diagnostic
	eachCallable(c.file, func(kind, name string, _ []*ast.Parameter, intents []*ast.FunctionalIntent, _ ast.Span) {
		seen := make(map[string]bool)
		for _, intent := range intents {
			if seen[intent.Text] {
				out = append(out, Diagnostic{
					URI: c.uri, Span: intent.Span(), Severity: Warning, Rule: "duplicate-intent",
					Message: fmt.Sprintf("%s %q repeats the same functional intent", kind, name),
				})
			}
			seen[intent.Text] = true
		}
	})
	return out
}
