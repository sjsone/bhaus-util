package language

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
)

func TestSwiftScaffolderRegistered(t *testing.T) {
	s, err := scaffold.Get("swift")
	if err != nil {
		t.Fatalf("Get(swift): %v", err)
	}
	if s.Language() != "swift" {
		t.Fatalf("Language(): got %q, want swift", s.Language())
	}
}

func TestSwiftClassWithMethod(t *testing.T) {
	decl := &ast.ClassDecl{
		Name: qname("Controller", "UserController"),
		Members: []ast.ClassMember{
			&ast.MethodMember{
				Name:       &ast.Ident{Name: "index"},
				Vis:        ast.VisibilityPublic,
				ReturnType: &ast.SimpleType{Name: "String"},
				Intents:    []*ast.FunctionalIntent{{Text: "return the index page"}},
			},
		},
	}
	out := render(t, mustGet(t, "swift"), decl)

	for _, want := range []string{
		"class UserController {",
		"public func index() -> String {",
		"// TODO: return the index page",
		`fatalError("not implemented")`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

func TestSwiftClassWithInheritance(t *testing.T) {
	decl := &ast.ClassDecl{
		Name:    qname("Controller", "UserController"),
		Extends: qname("Base", "Controller"),
		Implements: []*ast.QualifiedName{
			qname("Event", "Listener"),
		},
		Members: []ast.ClassMember{
			&ast.PropertyMember{
				Name: &ast.Ident{Name: "name"},
				Vis:  ast.VisibilityPrivate,
				Type: &ast.SimpleType{Name: "String"},
			},
		},
	}
	out := render(t, mustGet(t, "swift"), decl)

	if !strings.Contains(out, "class UserController : Controller, Listener {") {
		t.Errorf("missing class header with inheritance\n%s", out)
	}
	if !strings.Contains(out, "private var name: String") {
		t.Errorf("missing private property\n%s", out)
	}
}

func TestSwiftStruct(t *testing.T) {
	decl := &ast.StructDecl{
		Name: qname("Domain", "User"),
		Members: []ast.StructMember{
			&ast.PropertyMember{
				Name: &ast.Ident{Name: "name"},
				Vis:  ast.VisibilityPublic,
				Type: &ast.SimpleType{Name: "String"},
			},
			&ast.PropertyMember{
				Name: &ast.Ident{Name: "age"},
				Vis:  ast.VisibilityPrivate,
				Type: &ast.SimpleType{Name: "Integer"},
			},
		},
	}
	out := render(t, mustGet(t, "swift"), decl)

	if !strings.Contains(out, "struct User {") {
		t.Errorf("missing struct declaration\n%s", out)
	}
	if !strings.Contains(out, "public var name: String") {
		t.Errorf("missing public property\n%s", out)
	}
	if !strings.Contains(out, "private var age: Int") {
		t.Errorf("missing private property\n%s", out)
	}
}

func TestSwiftProtocol(t *testing.T) {
	decl := &ast.ProtocolDecl{
		Name: qname("Domain", "Repository"),
		Members: []ast.ProtocolMember{
			&ast.MethodMember{
				Name:       &ast.Ident{Name: "findById"},
				Vis:        ast.VisibilityPublic,
				Params:     []*ast.Parameter{{Type: &ast.SimpleType{Name: "Integer"}}},
				ReturnType: &ast.OptionalType{Inner: &ast.NamedType{Name: qname("Domain", "User")}},
			},
			&ast.PropertyMember{
				Name: &ast.Ident{Name: "count"},
				Vis:  ast.VisibilityPublic,
				Type: &ast.SimpleType{Name: "Integer"},
			},
		},
	}
	out := render(t, mustGet(t, "swift"), decl)

	if !strings.Contains(out, "protocol Repository {") {
		t.Errorf("missing protocol declaration\n%s", out)
	}
	if !strings.Contains(out, "func findById(arg0: Int) -> User?") {
		t.Errorf("missing method signature\n%s", out)
	}
	if !strings.Contains(out, "var count: Int { get }") {
		t.Errorf("missing property requirement\n%s", out)
	}
}

func TestSwiftFunction(t *testing.T) {
	decl := &ast.FunctionDecl{
		Name:   qname("calculateTotal"),
		Params: []*ast.Parameter{{Name: &ast.Ident{Name: "xs"}, Type: &ast.ArrayType{Elem: &ast.SimpleType{Name: "Integer"}}}},
		Result: &ast.SimpleType{Name: "Integer"},
	}
	out := render(t, mustGet(t, "swift"), decl)

	if !strings.Contains(out, "func calculateTotal(xs: [Int]) -> Int {") {
		t.Errorf("missing function signature\n%s", out)
	}
}

func TestSwiftTypes(t *testing.T) {
	// Test various type mappings
	tests := []struct {
		name      string
		bhausType ast.TypeRef
		want      string
	}{
		{"String", &ast.SimpleType{Name: "String"}, "String"},
		{"Integer", &ast.SimpleType{Name: "Integer"}, "Int"},
		{"Float", &ast.SimpleType{Name: "Float"}, "Double"},
		{"Boolean", &ast.SimpleType{Name: "Boolean"}, "Bool"},
		{"Array", &ast.ArrayType{Elem: &ast.SimpleType{Name: "String"}}, "[String]"},
		{"Optional", &ast.OptionalType{Inner: &ast.SimpleType{Name: "Integer"}}, "Int?"},
		{"Bits8", &ast.BitsType{Width: &ast.BitWidth{Value: 8}}, "UInt8"},
		{"Bits16", &ast.BitsType{Width: &ast.BitWidth{Value: 16}}, "UInt16"},
		{"Bits32", &ast.BitsType{Width: &ast.BitWidth{Value: 32}}, "UInt32"},
		{"Bits64", &ast.BitsType{Width: &ast.BitWidth{Value: 64}}, "UInt64"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := swiftTypes.Render(tt.bhausType)
			if got != tt.want {
				t.Errorf("swiftTypes.Render(%T) = %q, want %q", tt.bhausType, got, tt.want)
			}
		})
	}
}

func TestSwiftMethodWithParameters(t *testing.T) {
	decl := &ast.ClassDecl{
		Name: qname("Service", "UserService"),
		Members: []ast.ClassMember{
			&ast.MethodMember{
				Name:       &ast.Ident{Name: "createUser"},
				Vis:        ast.VisibilityPublic,
				Params:     []*ast.Parameter{{Name: &ast.Ident{Name: "name"}, Type: &ast.SimpleType{Name: "String"}}},
				ReturnType: &ast.SimpleType{Name: "Boolean"},
				Intents:    []*ast.FunctionalIntent{{Text: "create a new user"}},
			},
		},
	}
	out := render(t, mustGet(t, "swift"), decl)

	if !strings.Contains(out, "public func createUser(name: String) -> Bool {") {
		t.Errorf("missing method with parameters\n%s", out)
	}
	if !strings.Contains(out, "// TODO: create a new user") {
		t.Errorf("missing intent comment\n%s", out)
	}
}
