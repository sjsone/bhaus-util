package language

import (
	"fmt"
	"io"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
	"github.com/sjsone/bhaus-util/pkg/syntax/keyword"
)

func init() { scaffold.Register(tsScaffolder{}) }

// tsScaffolder emits rough TypeScript source. Visibility maps to the public, private and protected keywords. Nameless parameters (common in protocols) get positional names arg0, arg1, ... because TypeScript requires parameter names.
type tsScaffolder struct{}

func (tsScaffolder) Language() string { return "typescript" }

var tsTypes = scaffold.TypeMap{
	Simple: map[string]string{
		"String":          "string",
		"Integer":         "number",
		"Float":           "number",
		"Boolean":         "boolean",
		"Character":       "string",
		"UnsignedInteger": "number",
		"UnsignedFloat":   "number",
		"Unknown":         "unknown",
	},
	Array:    "Array<%s>",
	Iterable: "Iterable<%s>",
	Optional: "%s | null",
	Union:    "%s | %s",
	Named:    "%s",
	Bits:     func(int) string { return "number" },
}

func (tsScaffolder) Scaffold(decls []ast.Decl) ([]scaffold.GeneratedFile, error) {
	index := newTSDeclarations(decls)
	var files []scaffold.GeneratedFile
	for _, d := range decls {
		var name *ast.QualifiedName
		switch decl := d.(type) {
		case *ast.EnumDecl:
			name = decl.Name
		case *ast.ClassDecl:
			name = decl.Name
		case *ast.StructDecl:
			name = decl.Name
		case *ast.ProtocolDecl:
			name = decl.Name
		case *ast.FunctionDecl:
			name = decl.Name
		case *ast.ExternDecl:
			name = decl.Name
		default:
			continue // C4, INCLUDE and VERSION produce no TypeScript file.
		}
		r := newTSFile(name, index)
		var f *scaffold.GeneratedFile
		switch decl := d.(type) {
		case *ast.EnumDecl:
			f = enumFile("typescript", decl)
		case *ast.ClassDecl:
			f = r.classFile(decl)
		case *ast.StructDecl:
			f = r.interfaceFile(decl.Name.Simple(), scaffold.Members(decl.Members))
		case *ast.ProtocolDecl:
			f = r.interfaceFile(decl.Name.Simple(), scaffold.Members(decl.Members))
		case *ast.FunctionDecl:
			f = r.functionFile(decl.Name.Simple(), decl.Params, decl.Result, scaffold.Intents(decl.Intents))
		case *ast.ExternDecl:
			f = r.externFile(decl.Name.String())
		}
		f.Path = name.String() + ".ts"
		f.Content = r.importHeader() + f.Content
		files = append(files, *f)
	}
	return files, nil
}

func (r *tsFile) classFile(decl *ast.ClassDecl) *scaffold.GeneratedFile {
	var b strings.Builder
	r.emitClass(&b, decl)
	return &scaffold.GeneratedFile{Content: b.String()}
}

func (r *tsFile) interfaceFile(name string, ms []ast.ClassMember) *scaffold.GeneratedFile {
	var b strings.Builder
	r.emitInterface(&b, name, ms)
	return &scaffold.GeneratedFile{Content: b.String()}
}

func (r *tsFile) functionFile(name string, params []*ast.Parameter, result ast.TypeRef, ins []string) *scaffold.GeneratedFile {
	var b strings.Builder
	fmt.Fprintf(&b, "export function %s(%s)%s {\n", name, r.params(params), r.result(result))
	scaffold.WriteIntents(&b, "\t", "// TODO: ", ins)
	fmt.Fprint(&b, "\tthrow new Error(\"not implemented\");\n}\n\n")
	return &scaffold.GeneratedFile{Content: b.String()}
}

func (*tsFile) externFile(name string) *scaffold.GeneratedFile {
	var b strings.Builder
	fmt.Fprintf(&b, "// %s %s (defined elsewhere)\nexport {};\n\n", keyword.Extern, name)
	return &scaffold.GeneratedFile{Content: b.String()}
}

func (r *tsFile) emitClass(w io.Writer, decl *ast.ClassDecl) {
	header := "export class " + decl.Name.Simple()
	if decl.Extends != nil {
		header += " extends " + r.referenceName(decl.Extends)
	}
	if len(decl.Implements) > 0 {
		names := make([]string, len(decl.Implements))
		for i, impl := range decl.Implements {
			names[i] = r.referenceName(impl)
		}
		header += " implements " + strings.Join(names, ", ")
	}
	fmt.Fprintf(w, "%s {\n", header)
	for _, m := range scaffold.Members(decl.Members) {
		switch member := m.(type) {
		case *ast.PropertyMember:
			fmt.Fprintf(w, "\t%s %s: %s;\n", scaffold.VisLower(member.Vis), member.Name.Name, r.renderType(member.Type))
		case *ast.MethodMember:
			fmt.Fprintf(w, "\t%s %s(%s)%s {\n", scaffold.VisLower(member.Vis), member.Name.Name,
				r.params(member.Params), r.result(member.ReturnType))
			scaffold.WriteIntents(w, "\t\t", "// TODO: ", scaffold.Intents(member.Intents))
			fmt.Fprint(w, "\t\tthrow new Error(\"not implemented\");\n\t}\n")
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// emitInterface writes an interface for a PROTOCOL or STRUCT (property signatures and method signatures, no bodies, no visibility keywords).
func (r *tsFile) emitInterface(w io.Writer, name string, ms []ast.ClassMember) {
	fmt.Fprintf(w, "export interface %s {\n", name)
	for _, m := range ms {
		switch member := m.(type) {
		case *ast.PropertyMember:
			fmt.Fprintf(w, "\t%s: %s;\n", member.Name.Name, r.renderType(member.Type))
		case *ast.MethodMember:
			fmt.Fprintf(w, "\t%s(%s)%s;\n", member.Name.Name, r.params(member.Params), r.result(member.ReturnType))
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// params renders a comma-separated "name: type" list, naming anonymous params positionally (arg0, arg1, ...).
func (r *tsFile) params(params []*ast.Parameter) string {
	parts := make([]string, len(params))
	for i, p := range params {
		name := scaffold.ParamName(p, i)
		parts[i] = name + ": " + r.renderType(p.Type)
	}
	return strings.Join(parts, ", ")
}

// result renders a return type as ": T" or "" when there is none.
func (r *tsFile) result(t ast.TypeRef) string {
	if t == nil {
		return ""
	}
	return ": " + r.renderType(t)
}
