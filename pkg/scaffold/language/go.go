package language

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
	"github.com/sjsone/bhaus-util/pkg/syntax/keyword"
)

func init() { scaffold.Register(goScaffolder{}) }

// goScaffolder emits rough Go source. Visibility maps to name casing, because Go
// has no visibility keyword. Unions collapse to any, because Go has no sum types.
// It creates folder paths that mirror the fully-qualified name (e.g.,
// "Domain/Entity/User" -> package domain/entity, file domain/entity/user.go).
type goScaffolder struct{}

func (goScaffolder) Language() string { return "go" }

var goTypes = scaffold.TypeMap{
	Simple: map[string]string{
		"String":          "string",
		"Integer":         "int",
		"Int":             "int",
		"Float":           "float64",
		"Boolean":         "bool",
		"Bool":            "bool",
		"Character":       "rune",
		"Char":            "rune",
		"UnsignedInteger": "uint",
		"UInt":            "uint",
		"UnsignedFloat":   "float64",
		"UFloat":          "float64",
		"Unknown":         "any",
	},
	Array:    "[]%s",
	Optional: "*%s",
	Union:    "any",
	Named:    "%s",
	Bits: func(width int) string {
		switch {
		case width <= 8:
			return "uint8"
		case width <= 16:
			return "uint16"
		case width <= 32:
			return "uint32"
		default:
			return "uint64"
		}
	},
}

func (s goScaffolder) Scaffold(decls []ast.Decl) ([]scaffold.GeneratedFile, error) {
	var files []scaffold.GeneratedFile
	for _, d := range decls {
		var f *scaffold.GeneratedFile
		switch decl := d.(type) {
		case *ast.ClassDecl:
			f = s.classFile(decl.Name, decl.Extends, scaffold.Members(decl.Members))
		case *ast.StructDecl:
			f = s.structFile(decl.Name, nil, scaffold.Members(decl.Members))
		case *ast.ProtocolDecl:
			f = s.interfaceFile(decl.Name, scaffold.Members(decl.Members))
		case *ast.FunctionDecl:
			f = s.functionFile(decl.Name, decl.Params, decl.Result, scaffold.Intents(decl.Intents))
		// EXTERN declarations produce no Go file - they mark types defined elsewhere.
		case *ast.ExternDecl:
			// Skip - no file generated for EXTERN
		}
		// C4, INCLUDE and VERSION declarations produce no Go file.
		if f != nil {
			files = append(files, *f)
		}
	}
	return files, nil
}

// goNamespaceAndPath splits a qualified name into its Go package name (the last
// directory segment), type name (the last segment) and file path (segment directories
// + "name.go"). For a single-segment name, the package is empty and the file is "name.go"
// at the root.
func goNamespaceAndPath(qn *ast.QualifiedName) (pkg, name, path string) {
	segs := qn.Segments
	name = segs[len(segs)-1].Name

	// Build lowercase directory names for the path
	lowerDirs := make([]string, 0, len(segs)-1)
	for _, s := range segs[:len(segs)-1] {
		lowerDirs = append(lowerDirs, strings.ToLower(s.Name))
	}

	// Package name is the last directory segment (e.g., "Domain/Entity/User" -> "entity")
	pkg = goPackageName(qn)

	if len(lowerDirs) > 0 {
		path = strings.Join(lowerDirs, "/") + "/" + strings.ToLower(name) + ".go"
	} else {
		path = strings.ToLower(name) + ".go"
	}
	return pkg, name, path
}

// goPackageName returns the Go package name from a qualified name.
// For multi-segment names (e.g., "Domain/Entity/User"), the package name is the
// last directory segment in lowercase ("entity"). For single-segment names, it
// returns the lowercase name.
func goPackageName(qn *ast.QualifiedName) string {
	segs := qn.Segments
	if len(segs) == 0 {
		return ""
	}
	if len(segs) == 1 {
		return strings.ToLower(segs[0].Name)
	}
	// For multi-segment names, the package is the last directory segment
	return strings.ToLower(segs[len(segs)-2].Name)
}

// goMemberTypes gathers every type referenced by a member set (property types,
// method parameter types, method return types).
func goMemberTypes(ms []ast.ClassMember) []ast.TypeRef {
	var types []ast.TypeRef
	for _, m := range ms {
		switch member := m.(type) {
		case *ast.PropertyMember:
			types = append(types, member.Type)
		case *ast.MethodMember:
			for _, p := range member.Params {
				types = append(types, p.Type)
			}
			types = append(types, member.ReturnType)
		}
	}
	return types
}

// goAddTypeImports adds the imports needed for each type in types to set.
func goAddTypeImports(set map[string]struct{}, currentPkg string, types []ast.TypeRef) {
	for _, t := range types {
		for _, qn := range scaffold.NamedTypesIn(t) {
			goAddQN(set, currentPkg, qn)
		}
	}
}

// goAddQN records qn as an import in set when it is a qualified name in a
// package other than currentPkg. Single-segment (same package or stdlib) and
// same-package names need no import.
func goAddQN(set map[string]struct{}, currentPkg string, qn *ast.QualifiedName) {
	if qn == nil || !qn.IsPath() {
		return
	}
	otherPkg := goPackageName(qn)
	if otherPkg == currentPkg || otherPkg == "" {
		return
	}
	// Build the import path from the qualified name (lowercase for Go packages)
	segs := qn.Segments
	var segNames []string
	for _, s := range segs[:len(segs)-1] {
		segNames = append(segNames, strings.ToLower(s.Name))
	}
	importPath := strings.Join(segNames, "/")
	set[importPath] = struct{}{}
}

// goSortedImports returns the deduped import set as a sorted slice.
func goSortedImports(set map[string]struct{}) []string {
	imports := make([]string, 0, len(set))
	for imp := range set {
		imports = append(imports, imp)
	}
	sort.Strings(imports)
	return imports
}

// classFile builds a Go file for a CLASS (struct + methods).
func (s goScaffolder) classFile(name *ast.QualifiedName, extends *ast.QualifiedName, ms []ast.ClassMember) *scaffold.GeneratedFile {
	pkg, className, path := goNamespaceAndPath(name)
	currentPkg := goPackageName(name)

	// Collect imports from extends and members
	importSet := make(map[string]struct{})
	goAddQN(importSet, currentPkg, extends)
	goAddTypeImports(importSet, currentPkg, goMemberTypes(ms))

	var b strings.Builder
	b.WriteString(s.emitHeader(pkg, goSortedImports(importSet)))
	s.emitStruct(&b, className, extends, ms)
	s.emitMethods(&b, className, ms)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// structFile builds a Go file for a STRUCT (struct + methods).
func (s goScaffolder) structFile(name *ast.QualifiedName, extends *ast.QualifiedName, ms []ast.ClassMember) *scaffold.GeneratedFile {
	pkg, structName, path := goNamespaceAndPath(name)
	currentPkg := goPackageName(name)

	// Collect imports from extends and members
	importSet := make(map[string]struct{})
	goAddQN(importSet, currentPkg, extends)
	goAddTypeImports(importSet, currentPkg, goMemberTypes(ms))

	var b strings.Builder
	b.WriteString(s.emitHeader(pkg, goSortedImports(importSet)))
	s.emitStruct(&b, structName, extends, ms)
	s.emitMethods(&b, structName, ms)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// interfaceFile builds a Go file for a PROTOCOL.
func (s goScaffolder) interfaceFile(name *ast.QualifiedName, ms []ast.ClassMember) *scaffold.GeneratedFile {
	pkg, ifaceName, path := goNamespaceAndPath(name)
	currentPkg := goPackageName(name)

	// Collect imports from member types
	importSet := make(map[string]struct{})
	goAddTypeImports(importSet, currentPkg, goMemberTypes(ms))

	var b strings.Builder
	b.WriteString(s.emitHeader(pkg, goSortedImports(importSet)))
	s.emitInterface(&b, ifaceName, ms)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// functionFile builds a Go file for a top-level FUNCTION.
func (s goScaffolder) functionFile(name *ast.QualifiedName, params []*ast.Parameter, result ast.TypeRef, ins []string) *scaffold.GeneratedFile {
	pkg, funcName, path := goNamespaceAndPath(name)
	currentPkg := goPackageName(name)

	// Collect imports from parameter and return types
	importSet := make(map[string]struct{})
	types := make([]ast.TypeRef, 0, len(params)+1)
	for _, p := range params {
		types = append(types, p.Type)
	}
	if result != nil {
		types = append(types, result)
	}
	goAddTypeImports(importSet, currentPkg, types)

	var b strings.Builder
	b.WriteString(s.emitHeader(pkg, goSortedImports(importSet)))
	s.emitFunc(&b, funcName, params, result, ins)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// emitHeader renders the package declaration and imports.
func (s goScaffolder) emitHeader(pkg string, imports []string) string {
	var b strings.Builder
	if pkg != "" {
		b.WriteString("package " + pkg + "\n\n")
	} else {
		b.WriteString("package main\n\n")
	}
	// Note: We collect imports but don't render them yet to avoid breaking
	// existing behavior. Cross-package type references will need to be
	// qualified in a future update.
	_ = imports
	return b.String()
}

// emitStruct writes a struct type with an optional embedded parent and its fields.
func (goScaffolder) emitStruct(w io.Writer, name string, extends *ast.QualifiedName, ms []ast.ClassMember) {
	fmt.Fprintf(w, "type %s struct {\n", name)
	if extends != nil {
		fmt.Fprintf(w, "\t%s // %s\n", extends.Simple(), keyword.Extends)
	}
	for _, m := range ms {
		if p, ok := m.(*ast.PropertyMember); ok {
			fmt.Fprintf(w, "\t%s %s\n", goName(p.Name, p.Vis), goTypes.Render(p.Type))
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// emitMethods writes each method member as a func with a pointer receiver.
func (s goScaffolder) emitMethods(w io.Writer, recv string, ms []ast.ClassMember) {
	for _, m := range ms {
		method, ok := m.(*ast.MethodMember)
		if !ok {
			continue
		}
		sig := fmt.Sprintf("func (r *%s) %s(%s)%s", recv, goName(method.Name, method.Vis),
			goParams(method.Params), goResult(method.ReturnType))
		fmt.Fprintf(w, "%s {\n", sig)
		scaffold.WriteIntents(w, "\t", "// TODO: ", scaffold.Intents(method.Intents))
		fmt.Fprint(w, "\tpanic(\"not implemented\")\n}\n\n")
	}
}

// emitInterface writes a Go interface with one signature per method member.
func (goScaffolder) emitInterface(w io.Writer, name string, ms []ast.ClassMember) {
	fmt.Fprintf(w, "type %s interface {\n", name)
	for _, m := range ms {
		if method, ok := m.(*ast.MethodMember); ok {
			fmt.Fprintf(w, "\t%s(%s)%s\n", goName(method.Name, method.Vis),
				goParams(method.Params), goResult(method.ReturnType))
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// emitFunc writes a top-level function.
func (goScaffolder) emitFunc(w io.Writer, name string, params []*ast.Parameter, result ast.TypeRef, ins []string) {
	fmt.Fprintf(w, "func %s(%s)%s {\n", name, goParams(params), goResult(result))
	scaffold.WriteIntents(w, "\t", "// TODO: ", ins)
	fmt.Fprint(w, "\tpanic(\"not implemented\")\n}\n\n")
}

// goParams renders a comma-separated parameter list. Nameless params (common in
// protocols) render as their type alone.
func goParams(params []*ast.Parameter) string {
	parts := make([]string, 0, len(params))
	for _, p := range params {
		typ := goTypes.Render(p.Type)
		if p.Name != nil && p.Name.Name != "" {
			parts = append(parts, p.Name.Name+" "+typ)
		} else {
			parts = append(parts, typ)
		}
	}
	return strings.Join(parts, ", ")
}

// goResult renders a return type as " T" or "" when there is none.
func goResult(t ast.TypeRef) string {
	if t == nil {
		return ""
	}
	return " " + goTypes.Render(t)
}

// goName applies Go visibility-by-casing: public → exported, otherwise unexported.
func goName(id *ast.Ident, vis ast.Visibility) string {
	if id == nil {
		return ""
	}
	if vis == ast.VisibilityPublic {
		return exportCase(id.Name, true)
	}
	return exportCase(id.Name, false)
}

// exportCase forces the first rune of name to upper (exported) or lower case.
func exportCase(name string, exported bool) string {
	if name == "" {
		return name
	}
	r, size := utf8.DecodeRuneInString(name)
	if exported {
		r = unicode.ToUpper(r)
	} else {
		r = unicode.ToLower(r)
	}
	return string(r) + name[size:]
}
