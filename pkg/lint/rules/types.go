package rules

import (
	"fmt"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

func ruleUnknownType(c *context) []Diagnostic {
	var out []Diagnostic
	ast.Inspect(c.file, func(node ast.Node) bool {
		if simple, ok := node.(*ast.SimpleType); ok && simple.Name == "Unknown" {
			out = append(out, Diagnostic{
				URI: c.uri, Span: ast.SpanOf(simple), Severity: Warning, Rule: "unknown-type",
				Message: `type "Unknown" should be avoided; consider a specific type`,
			})
		}
		return true
	})
	return out
}

func ruleRedundantUnion(c *context) []Diagnostic {
	var out []Diagnostic
	ast.Inspect(c.file, func(node ast.Node) bool {
		union, ok := node.(*ast.UnionType)
		if ok && typeEqual(union.Left, union.Right) {
			out = append(out, Diagnostic{
				URI: c.uri, Span: union.Span(), Severity: Warning, Rule: "redundant-union",
				Message: fmt.Sprintf("both operands of this union are %s", typeKey(union.Left)),
			})
		}
		return true
	})
	return out
}

func ruleBitsWidth(c *context) []Diagnostic {
	var out []Diagnostic
	ast.Inspect(c.file, func(node ast.Node) bool {
		bits, ok := node.(*ast.BitsType)
		if ok && bits.Width != nil && bits.Width.Value == 0 {
			out = append(out, Diagnostic{
				URI: c.uri, Span: bits.Width.Span(), Severity: Error, Rule: "bits-width",
				Message: "bit width must be greater than zero",
			})
		}
		return true
	})
	return out
}

func typeKey(typeRef ast.TypeRef) string {
	switch typeRef := typeRef.(type) {
	case *ast.SimpleType:
		return typeRef.Name
	case *ast.NamedType:
		return typeRef.Name.String()
	case *ast.ArrayType:
		return "Array[" + typeKey(typeRef.Elem) + "]"
	case *ast.IterableType:
		return "Iterable[" + typeKey(typeRef.Elem) + "]"
	case *ast.BitsType:
		if typeRef.Width == nil {
			return "Bits<?>"
		}
		return fmt.Sprintf("Bits<%d>", typeRef.Width.Value)
	case *ast.OptionalType:
		return "?" + typeKey(typeRef.Inner)
	case *ast.UnionType:
		return typeKey(typeRef.Left) + " | " + typeKey(typeRef.Right)
	case nil:
		return "void"
	default:
		return fmt.Sprintf("%T", typeRef)
	}
}

func typeEqual(left, right ast.TypeRef) bool {
	return typeKey(left) == typeKey(right)
}
