// Package format prints BHaus ASTs in a canonical layout. It does not modify the input tree or follow INCLUDE directives.
package format

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/parser"
	"github.com/sjsone/bhaus-util/pkg/syntax/keyword"
)

// File reprints the whole tree using four-space indentation, canonical FUNCTION spelling and a final newline. Comments are retained as standalone lines near their original nodes; whitespace and inline comment placement are normalized. Source spans are used only for comment placement and C4 sibling order. New nodes may have zero spans. Reparse the result before using source positions. Invalid input trees and output with syntax errors are rejected.
func File(file *ast.File) ([]byte, error) {
	if file == nil {
		return nil, fmt.Errorf("format: nil file")
	}
	if len(file.Errors) != 0 {
		return nil, fmt.Errorf("format: cannot print a file with syntax errors")
	}
	root, err := build(file)
	if err != nil {
		return nil, fmt.Errorf("format: %w", err)
	}
	comments := append([]*ast.Comment(nil), file.Comments...)
	for _, comment := range comments {
		if comment == nil || !utf8.ValidString(comment.Text) || strings.ContainsAny(comment.Text, "\r\n") {
			return nil, fmt.Errorf("format: invalid comment")
		}
	}
	sort.SliceStable(comments, func(i, j int) bool { return comments[i].Pos().Offset < comments[j].Pos().Offset })
	for _, comment := range comments {
		root.place(comment)
	}
	var out strings.Builder
	root.write(&out, -1)
	content := []byte(out.String())
	parsed, err := parser.Parse(file.URI, string(content))
	if err != nil {
		return nil, fmt.Errorf("format: validating output: %w", err)
	}
	if len(parsed.Errors) != 0 {
		return nil, fmt.Errorf("format: AST cannot be represented as valid BHaus: %s", parsed.Errors[0].Message)
	}
	return content, nil
}

// element represents one printable line and its body. Comments from the AST's flat comment list are assigned here without mutating or annotating the AST.
type element struct {
	node     ast.Node
	line     string
	children []*element
	leading  []*ast.Comment
	trailing []*ast.Comment
}

func positioned(n ast.Node) bool { return n.End().Offset > n.Pos().Offset }

func (e *element) place(comment *ast.Comment) {
	for _, child := range e.children {
		if !positioned(child.node) {
			continue
		}
		if comment.Pos().Offset >= child.node.Pos().Offset && comment.End().Offset <= child.node.End().Offset {
			child.place(comment)
			return
		}
		if comment.Pos().Offset < child.node.Pos().Offset {
			child.leading = append(child.leading, comment)
			return
		}
	}
	if len(e.children) == 0 && e.line != "" {
		// A comment embedded in a signature becomes a leading comment.
		e.leading = append(e.leading, comment)
	} else {
		e.trailing = append(e.trailing, comment)
	}
}

func (e *element) write(out *strings.Builder, depth int) {
	writeComments(out, depth, e.leading)
	if e.line != "" {
		writeLine(out, depth, e.line)
	}
	for i, child := range e.children {
		if depth == -1 && i > 0 && (!directive(e.children[i-1].node) || !directive(child.node)) {
			out.WriteByte('\n')
		}
		child.write(out, depth+1)
	}
	writeComments(out, depth+1, e.trailing)
}

func writeLine(out *strings.Builder, depth int, line string) {
	out.WriteString(strings.Repeat("    ", max(0, depth)))
	out.WriteString(line)
	out.WriteByte('\n')
}

func writeComments(out *strings.Builder, depth int, comments []*ast.Comment) {
	for i, comment := range comments {
		if i > 0 && comment.Pos().Line > comments[i-1].End().Line+1 {
			// Blank lines separate comment blocks, which may contain markdown.
			out.WriteByte('\n')
		}
		line := "#"
		if text := strings.TrimSpace(comment.Text); text != "" {
			line += " " + text
		}
		writeLine(out, depth, line)
	}
}

func directive(n ast.Node) bool {
	switch n.(type) {
	case *ast.VersionDecl, *ast.IncludeDecl, *ast.ExternDecl:
		return true
	}
	return false
}

func build(node ast.Node) (*element, error) {
	if node == nil || reflect.ValueOf(node).IsNil() {
		return nil, fmt.Errorf("nil AST node")
	}
	e := &element{node: node}
	var children []ast.Node
	switch n := node.(type) {
	case *ast.File:
		for _, decl := range n.Decls {
			children = append(children, decl)
		}
	case *ast.VersionDecl:
		if strings.ContainsAny(n.Version, " \t\r\n#") {
			return nil, fmt.Errorf("invalid version")
		}
		e.line = keyword.Version + " " + n.Version
	case *ast.IncludeDecl:
		for _, c := range n.Pattern {
			if !identifierChar(c) && !strings.ContainsRune("*./", c) {
				return nil, fmt.Errorf("invalid INCLUDE pattern")
			}
		}
		e.line = keyword.Include + " " + n.Pattern
	case *ast.ExternDecl:
		e.line = keyword.Extern + " " + qualified(n.Name)
	case *ast.EnumDecl:
		if len(n.Cases) == 0 {
			return nil, fmt.Errorf("enum must contain at least one case")
		}
		e.line = keyword.Enum + " " + qualified(n.Name) + ":"
		for _, c := range n.Cases {
			children = append(children, c)
		}
	case *ast.EnumCase:
		e.line = keyword.Case + " " + ident(n.Name)
	case *ast.ClassDecl:
		e.line = keyword.Class + " " + qualified(n.Name)
		if n.Extends != nil {
			e.line += " " + keyword.Extends + " " + qualified(n.Extends)
		}
		if len(n.Implements) > 0 {
			names := make([]string, len(n.Implements))
			for i, name := range n.Implements {
				names[i] = qualified(name)
			}
			e.line += " " + keyword.Implements + " " + strings.Join(names, ", ")
		}
		e.line += ":"
		for _, member := range n.Members {
			children = append(children, member)
		}
	case *ast.StructDecl:
		e.line = keyword.Struct + " " + qualified(n.Name) + ":"
		for _, member := range n.Members {
			children = append(children, member)
		}
	case *ast.ProtocolDecl:
		e.line = keyword.Protocol + " " + qualified(n.Name) + ":"
		for _, member := range n.Members {
			children = append(children, member)
		}
	case *ast.FunctionDecl:
		signature, err := callable(qualified(n.Name), n.Params, n.Result)
		if err != nil {
			return nil, err
		}
		e.line = keyword.Function + " " + signature
		for _, intent := range n.Intents {
			children = append(children, intent)
		}
	case *ast.MethodMember:
		signature, err := callable(ident(n.Name), n.Params, n.ReturnType)
		if err != nil {
			return nil, err
		}
		if n.Vis > ast.VisibilityProtected {
			return nil, fmt.Errorf("invalid method visibility")
		}
		e.line = n.Vis.String() + " " + signature
		if n.Override {
			e.line = keyword.Override + " " + e.line
		}
		for _, intent := range n.Intents {
			children = append(children, intent)
		}
	case *ast.PropertyMember:
		typ, err := typeName(n.Type)
		if err != nil {
			return nil, err
		}
		if n.Vis > ast.VisibilityProtected {
			return nil, fmt.Errorf("invalid property visibility")
		}
		e.line = n.Vis.String() + " " + ident(n.Name) + ": " + typ
	case *ast.FunctionalIntent:
		if !utf8.ValidString(n.Text) || strings.TrimSpace(n.Text) == "" || strings.ContainsAny(n.Text, "\r\n") {
			return nil, fmt.Errorf("intent must be nonempty and contain a single line")
		}
		e.line = "> " + strings.TrimSpace(n.Text)
	case *ast.SystemDecl:
		if strings.ContainsRune(n.Description, '"') {
			return nil, fmt.Errorf("C4 descriptions cannot contain quotes")
		}
		e.line = c4Header(keyword.System, n.Name, n.Description)
		for _, connection := range n.Connections {
			children = append(children, connection)
		}
		for _, container := range n.Containers {
			children = append(children, container)
		}
		orderC4(children)
	case *ast.ContainerDecl:
		if strings.ContainsRune(n.Description, '"') {
			return nil, fmt.Errorf("C4 descriptions cannot contain quotes")
		}
		e.line = c4Header(keyword.Container, n.Name, n.Description)
		for _, connection := range n.Connections {
			children = append(children, connection)
		}
		for _, component := range n.Components {
			children = append(children, component)
		}
		orderC4(children)
	case *ast.ComponentDecl:
		if strings.ContainsRune(n.Description, '"') {
			return nil, fmt.Errorf("C4 descriptions cannot contain quotes")
		}
		e.line = c4Header(keyword.Component, n.Name, n.Description)
		for _, connection := range n.Connections {
			children = append(children, connection)
		}
	case *ast.ConnectionDecl:
		if n.Arrow > ast.ArrowShorthand {
			return nil, fmt.Errorf("invalid connection arrow")
		}
		e.line = keyword.Connection + " " + c4Path(n.Source) + " " + n.Arrow.String() + " " + c4Path(n.Target)
	case *ast.ConnectionShorthand:
		e.line = keyword.Connection + " => " + c4Path(n.Target)
	default:
		return nil, fmt.Errorf("unsupported printable node %T", node)
	}
	if !utf8.ValidString(e.line) {
		return nil, fmt.Errorf("invalid UTF-8 in %T", node)
	}
	for _, child := range children {
		entry, err := build(child)
		if err != nil {
			return nil, err
		}
		e.children = append(e.children, entry)
	}
	return e, nil
}

// C4 child kinds live in separate AST slices. Merge parsed nodes by source position. Unpositioned connections precede nested blocks, since indentation does not end a BHaus block and a later shorthand would bind to its last child.
func orderC4(nodes []ast.Node) {
	sort.SliceStable(nodes, func(i, j int) bool {
		a, b := nodes[i], nodes[j]
		if a == nil || b == nil || reflect.ValueOf(a).IsNil() || reflect.ValueOf(b).IsNil() {
			return false
		}
		rank := func(n ast.Node) int {
			if positioned(n) {
				return 1
			}
			if _, ok := n.(*ast.ConnectionShorthand); ok {
				return 0
			}
			return 2
		}
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		return a.Pos().Offset < b.Pos().Offset
	})
}

func ident(n *ast.Ident) string {
	if n == nil || n.Name == "" {
		return ""
	}
	for i, c := range n.Name {
		if !identifierChar(c) || (i == 0 && c >= '0' && c <= '9') {
			return ""
		}
	}
	return n.Name
}

func identifierChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func qualified(n *ast.QualifiedName) string {
	if n == nil {
		return ""
	}
	parts := make([]string, len(n.Segments))
	for i, part := range n.Segments {
		parts[i] = ident(part)
	}
	return strings.Join(parts, "/")
}

func c4Path(n *ast.C4Path) string {
	if n == nil {
		return ""
	}
	parts := make([]string, len(n.Segments))
	for i, part := range n.Segments {
		parts[i] = ident(part)
	}
	return strings.Join(parts, ".")
}

func c4Header(kind string, name *ast.Ident, description string) string {
	header := kind + " " + ident(name)
	if description != "" {
		// BHaus descriptions do not support escaped quotes. Output validation rejects labels that cannot be represented by the grammar.
		header += " \"" + description + "\""
	}
	return header + ":"
}

func callable(name string, params []*ast.Parameter, result ast.TypeRef) (string, error) {
	parts := make([]string, len(params))
	for i, param := range params {
		if param == nil {
			return "", fmt.Errorf("nil parameter")
		}
		typ, err := typeName(param.Type)
		if err != nil {
			return "", err
		}
		parts[i] = typ
		if param.Name != nil {
			parts[i] = ident(param.Name) + ": " + typ
		}
	}
	signature := name + "(" + strings.Join(parts, ", ") + ")"
	if result != nil {
		typ, err := typeName(result)
		if err != nil {
			return "", err
		}
		signature += ": " + typ
	}
	return signature, nil
}

func typeName(typ ast.TypeRef) (string, error) {
	if typ == nil || reflect.ValueOf(typ).IsNil() {
		return "", fmt.Errorf("missing type")
	}
	switch t := typ.(type) {
	case *ast.SimpleType:
		switch t.Name {
		case "Character", "String", "Integer", "Float", "Boolean", "UnsignedInteger", "UnsignedFloat", "Unknown":
			return t.Name, nil
		}
		return "", fmt.Errorf("invalid simple type %q", t.Name)
	case *ast.NamedType:
		return qualified(t.Name), nil
	case *ast.ArrayType:
		elem, err := typeName(t.Elem)
		return "Array[" + elem + "]", err
	case *ast.IterableType:
		elem, err := typeName(t.Elem)
		return "Iterable[" + elem + "]", err
	case *ast.BitsType:
		if t.Width == nil {
			return "", fmt.Errorf("missing bit width")
		}
		return fmt.Sprintf("Bits<%d>", t.Width.Value), nil
	case *ast.OptionalType:
		inner, err := typeName(t.Inner)
		return "?" + inner, err
	case *ast.UnionType:
		for _, branch := range []ast.TypeRef{t.Left, t.Right} {
			switch branch.(type) {
			case *ast.OptionalType, *ast.UnionType:
				return "", fmt.Errorf("union operands cannot be optional types or nested unions")
			}
		}
		left, err := typeName(t.Left)
		if err != nil {
			return "", err
		}
		right, err := typeName(t.Right)
		return left + " | " + right, err
	}
	return "", fmt.Errorf("unsupported type %T", typ)
}
