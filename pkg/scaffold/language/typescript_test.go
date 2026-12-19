package language

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
)

func TestTypeScriptCompoundTypeGrouping(t *testing.T) {
	text := &ast.SimpleType{Name: "String"}
	number := &ast.SimpleType{Name: "Integer"}
	optional := func(t ast.TypeRef) ast.TypeRef { return &ast.OptionalType{Inner: t} }
	array := func(t ast.TypeRef) ast.TypeRef { return &ast.ArrayType{Elem: t} }
	union := &ast.UnionType{Left: text, Right: number}
	for _, tc := range []struct {
		name string
		typ  ast.TypeRef
		want string
	}{
		{"primitive", array(text), "Array<string>"},
		{"nullable elements", array(optional(text)), "Array<string | null>"},
		{"union elements", array(union), "Array<string | number>"},
		{"nullable array", optional(array(text)), "Array<string> | null"},
		{"nested nullable arrays", array(optional(array(optional(union)))), "Array<Array<string | number | null> | null>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := render(t, mustGet(t, "typescript"), &ast.StructDecl{
				Name: qname("Bag"), Members: []ast.StructMember{
					&ast.PropertyMember{Name: &ast.Ident{Name: "values"}, Type: tc.typ},
				},
			})
			if !strings.Contains(out, "values: "+tc.want+";") {
				t.Fatalf("wrong type grouping, want %q:\n%s", tc.want, out)
			}
		})
	}
}

func TestTSClassWithMethodAndImplements(t *testing.T) {
	decl := &ast.ClassDecl{
		Name:       qname("UserController"),
		Implements: []*ast.QualifiedName{qname("Http", "Handler")},
		Members: []ast.ClassMember{
			&ast.MethodMember{
				Name:       &ast.Ident{Name: "index"},
				Vis:        ast.VisibilityPublic,
				ReturnType: &ast.SimpleType{Name: "String"},
				Intents:    []*ast.FunctionalIntent{{Text: "render index"}},
			},
		},
	}
	out := render(t, mustGet(t, "typescript"), decl)
	for _, want := range []string{
		"class UserController implements Handler {",
		"public index(): string {",
		"// TODO: render index",
		`throw new Error("not implemented")`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

func TestTSInterfaceAndOptionalType(t *testing.T) {
	decl := &ast.ProtocolDecl{
		Name: qname("Repository"),
		Members: []ast.ProtocolMember{
			&ast.MethodMember{
				Name:       &ast.Ident{Name: "findById"},
				Vis:        ast.VisibilityPublic,
				Params:     []*ast.Parameter{{Type: &ast.SimpleType{Name: "Integer"}}},
				ReturnType: &ast.OptionalType{Inner: &ast.NamedType{Name: qname("Domain", "User")}},
			},
		},
	}
	out := render(t, mustGet(t, "typescript"), decl)
	if !strings.Contains(out, "interface Repository {") {
		t.Errorf("missing interface\n%s", out)
	}
	if !strings.Contains(out, "findById(arg0: number): User | null;") {
		t.Errorf("missing method signature\n%s", out)
	}
}

func TestTSStructAsInterface(t *testing.T) {
	decl := &ast.StructDecl{
		Name: qname("User"),
		Members: []ast.StructMember{
			&ast.PropertyMember{Name: &ast.Ident{Name: "name"}, Vis: ast.VisibilityPublic, Type: &ast.SimpleType{Name: "String"}},
		},
	}
	out := render(t, mustGet(t, "typescript"), decl)
	if !strings.Contains(out, "interface User {") || !strings.Contains(out, "name: string;") {
		t.Errorf("missing interface property\n%s", out)
	}
}

func TestTSUnionAndArray(t *testing.T) {
	decl := &ast.FunctionDecl{
		Name:   qname("pick"),
		Params: []*ast.Parameter{{Name: &ast.Ident{Name: "xs"}, Type: &ast.ArrayType{Elem: &ast.SimpleType{Name: "String"}}}},
		Result: &ast.UnionType{Left: &ast.SimpleType{Name: "String"}, Right: &ast.SimpleType{Name: "Integer"}},
	}
	out := render(t, mustGet(t, "typescript"), decl)
	if !strings.Contains(out, "function pick(xs: Array<string>): string | number {") {
		t.Errorf("missing function signature\n%s", out)
	}
}

func TestTSQualifiedOutputPaths(t *testing.T) {
	for _, test := range []struct {
		name string
		decl func(*ast.QualifiedName) ast.Decl
	}{
		{"class", func(name *ast.QualifiedName) ast.Decl { return &ast.ClassDecl{Name: name} }},
		{"struct", func(name *ast.QualifiedName) ast.Decl { return &ast.StructDecl{Name: name} }},
		{"protocol", func(name *ast.QualifiedName) ast.Decl { return &ast.ProtocolDecl{Name: name} }},
		{"function", func(name *ast.QualifiedName) ast.Decl { return &ast.FunctionDecl{Name: name} }},
		{"extern", func(name *ast.QualifiedName) ast.Decl { return &ast.ExternDecl{Name: name} }},
	} {
		t.Run(test.name, func(t *testing.T) {
			files, err := mustGet(t, "typescript").Scaffold([]ast.Decl{
				test.decl(qname("A", "Item")), test.decl(qname("B", "Item")), test.decl(qname("Item")),
			})
			if err != nil {
				t.Fatal(err)
			}
			for i, want := range []string{"A/Item.ts", "B/Item.ts", "Item.ts"} {
				if len(files) != 3 || files[i].Path != want {
					t.Fatalf("output paths = %v; want A/Item.ts, B/Item.ts, Item.ts", files)
				}
			}
		})
	}
}

func TestTSModulesDisambiguateReferences(t *testing.T) {
	files, err := mustGet(t, "typescript").Scaffold([]ast.Decl{
		&ast.StructDecl{Name: qname("A", "User")},
		&ast.StructDecl{Name: qname("B", "User")},
		&ast.ClassDecl{
			Name: qname("Service", "User"),
			Members: []ast.ClassMember{
				&ast.PropertyMember{Name: &ast.Ident{Name: "first"}, Vis: ast.VisibilityPublic, Type: &ast.NamedType{Name: qname("A", "User")}},
				&ast.PropertyMember{Name: &ast.Ident{Name: "second"}, Vis: ast.VisibilityPublic, Type: &ast.NamedType{Name: qname("B", "User")}},
				&ast.PropertyMember{Name: &ast.Ident{Name: "self"}, Vis: ast.VisibilityPublic, Type: &ast.OptionalType{Inner: &ast.NamedType{Name: qname("Service", "User")}}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]scaffold.GeneratedFile)
	for _, file := range files {
		byPath[file.Path] = file
	}
	for _, path := range []string{"A/User.ts", "B/User.ts"} {
		if !strings.Contains(byPath[path].Content, "export interface User {") {
			t.Errorf("%s must export its own User interface", path)
		}
	}
	content := byPath["Service/User.ts"].Content
	for _, want := range []string{
		`import { User as User2 } from "../A/User";`,
		`import { User as User3 } from "../B/User";`,
		"export class User {", "public first: User2;", "public second: User3;", "public self: User | null;",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("missing %q in Service/User.ts:\n%s", want, content)
		}
	}
}

func TestTSModuleImportsInSignaturesAndInheritance(t *testing.T) {
	files, err := mustGet(t, "typescript").Scaffold([]ast.Decl{
		&ast.ClassDecl{Name: qname("Models", "Base")},
		&ast.ProtocolDecl{Name: qname("Contracts", "Repository")},
		&ast.StructDecl{Name: qname("Models", "Item")},
		&ast.ClassDecl{
			Name: qname("Models", "User"), Extends: qname("Base"),
			Implements: []*ast.QualifiedName{qname("Contracts", "Repository")},
			Members: []ast.ClassMember{&ast.MethodMember{
				Name: &ast.Ident{Name: "find"}, Vis: ast.VisibilityPublic,
				Params:     []*ast.Parameter{{Type: &ast.ArrayType{Elem: &ast.NamedType{Name: qname("Item")}}}},
				ReturnType: &ast.OptionalType{Inner: &ast.NamedType{Name: qname("Models", "Item")}},
			}},
		},
		&ast.FunctionDecl{
			Name:   qname("Helpers", "find"),
			Params: []*ast.Parameter{{Type: &ast.NamedType{Name: qname("Models", "Item")}}},
			Result: &ast.NamedType{Name: qname("Models", "Item")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		switch file.Path {
		case "Models/User.ts":
			for _, want := range []string{
				`import { Base } from "./Base";`,
				`import { Repository } from "../Contracts/Repository";`,
				`import { Item } from "./Item";`,
				"export class User extends Base implements Repository {",
				"public find(arg0: Array<Item>): Item | null {",
			} {
				if !strings.Contains(file.Content, want) {
					t.Errorf("missing %q in %s:\n%s", want, file.Path, file.Content)
				}
			}
			if strings.Count(file.Content, `import { Item }`) != 1 {
				t.Errorf("Item must be imported once:\n%s", file.Content)
			}
		case "Helpers/find.ts":
			for _, want := range []string{`import { Item } from "../Models/Item";`, "export function find(arg0: Item): Item {"} {
				if !strings.Contains(file.Content, want) {
					t.Errorf("missing %q in %s:\n%s", want, file.Path, file.Content)
				}
			}
		}
	}
}
