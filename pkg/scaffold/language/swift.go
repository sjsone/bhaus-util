package language

import (
	"fmt"
	"io"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
)

func init() { scaffold.Register(swiftScaffolder{}) }

// swiftScaffolder emits rough Swift/SwiftUI source. Swift uses similar visibility
// keywords to TypeScript (public, private, internal). Structs map to Swift structs,
// classes map to Swift classes, protocols map to Swift protocols. Arrays use [T],
// optionals use T?, unions use either enums or Any depending on context.
type swiftScaffolder struct{}

func (swiftScaffolder) Language() string { return "swift" }

var swiftTypes = scaffold.TypeMap{
	Simple: map[string]string{
		"String":          "String",
		"Integer":         "Int",
		"Int":             "Int",
		"Float":           "Double",
		"Boolean":         "Bool",
		"Bool":            "Bool",
		"Character":       "Character",
		"Char":            "Character",
		"UnsignedInteger": "UInt",
		"UInt":            "UInt",
		"UnsignedFloat":   "Double",
		"UFloat":          "Double",
		"Unknown":         "Any",
	},
	Array:    "[%s]",
	Optional: "%s?",
	Union:    "Any", // Swift has enums but we can't auto-generate them from arbitrary unions
	Named:    "%s",
	Bits: func(width int) string {
		switch {
		case width <= 8:
			return "UInt8"
		case width <= 16:
			return "UInt16"
		case width <= 32:
			return "UInt32"
		default:
			return "UInt64"
		}
	},
}

func (s swiftScaffolder) Scaffold(decls []ast.Decl) ([]scaffold.GeneratedFile, error) {
	var files []scaffold.GeneratedFile
	for _, d := range decls {
		var f *scaffold.GeneratedFile
		switch decl := d.(type) {
		case *ast.ClassDecl:
			f = s.classFile(decl.Name, decl.Extends, decl.Implements, scaffold.Members(decl.Members))
		case *ast.StructDecl:
			// In Swift, structs are value types. We'll render them as Swift structs.
			f = s.structFile(decl.Name, scaffold.Members(decl.Members))
		case *ast.ProtocolDecl:
			f = s.protocolFile(decl.Name, scaffold.Members(decl.Members))
		case *ast.FunctionDecl:
			f = s.functionFile(decl.Name, decl.Params, decl.Result, scaffold.Intents(decl.Intents))
		case *ast.ExternDecl:
			// EXTERN declarations produce no Swift file - they mark types defined elsewhere.
			// We could generate typealiases but skip for now.
		}
		// C4, INCLUDE and VERSION declarations produce no Swift file.
		if f != nil {
			files = append(files, *f)
		}
	}
	return files, nil
}

// swiftFileInfo splits a qualified name into its Swift module path (for file organization),
// type name (the last segment) and file path (segment directories + "Name.swift").
func swiftFileInfo(qn *ast.QualifiedName) (modulePath, name, path string) {
	segs := qn.Segments
	name = segs[len(segs)-1].Name

	// Build directory names for the path
	dirs := make([]string, 0, len(segs)-1)
	for _, s := range segs[:len(segs)-1] {
		dirs = append(dirs, s.Name)
	}

	// Module path is the joined directory segments
	modulePath = strings.Join(dirs, "/")

	if len(dirs) > 0 {
		path = modulePath + "/" + name + ".swift"
	} else {
		path = name + ".swift"
	}
	return modulePath, name, path
}

// swiftTypeName returns the Swift type name from a qualified name.
// For same-module references, we use the simple name. For cross-module,
// we'd need to import, but Swift doesn't have a standard import system in
// the same way - it uses module names. For simplicity, we'll use the simple name.
func swiftTypeName(qn *ast.QualifiedName) string {
	if qn == nil || len(qn.Segments) == 0 {
		return ""
	}
	return qn.Segments[len(qn.Segments)-1].Name
}

// classFile builds a Swift file for a CLASS.
func (s swiftScaffolder) classFile(name, extends *ast.QualifiedName, impls []*ast.QualifiedName, ms []ast.ClassMember) *scaffold.GeneratedFile {
	_, className, path := swiftFileInfo(name)

	var b strings.Builder
	s.emitClass(&b, className, extends, impls, ms)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// structFile builds a Swift file for a STRUCT (value type).
func (s swiftScaffolder) structFile(name *ast.QualifiedName, ms []ast.ClassMember) *scaffold.GeneratedFile {
	_, structName, path := swiftFileInfo(name)

	var b strings.Builder
	s.emitStruct(&b, structName, ms)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// protocolFile builds a Swift file for a PROTOCOL.
func (s swiftScaffolder) protocolFile(name *ast.QualifiedName, ms []ast.ClassMember) *scaffold.GeneratedFile {
	_, protocolName, path := swiftFileInfo(name)

	var b strings.Builder
	s.emitProtocol(&b, protocolName, ms)
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// functionFile builds a Swift file for a top-level FUNCTION.
func (s swiftScaffolder) functionFile(name *ast.QualifiedName, params []*ast.Parameter, result ast.TypeRef, ins []string) *scaffold.GeneratedFile {
	_, funcName, path := swiftFileInfo(name)

	var b strings.Builder
	fmt.Fprintf(&b, "func %s(%s)%s {\n", funcName, swiftParams(params), swiftResult(result))
	scaffold.WriteIntents(&b, "\t", "// TODO: ", ins)
	fmt.Fprint(&b, "\tfatalError(\"not implemented\")\n}\n\n")
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}

// emitClass writes a Swift class with optional superclass and protocol conformance.
func (s swiftScaffolder) emitClass(w io.Writer, name string, extends *ast.QualifiedName, impls []*ast.QualifiedName, ms []ast.ClassMember) {
	header := "class " + name
	if extends != nil {
		header += " : " + swiftTypeName(extends)
	}
	if len(impls) > 0 {
		names := make([]string, len(impls))
		for i, impl := range impls {
			names[i] = swiftTypeName(impl)
		}
		if extends != nil {
			header += ", " + strings.Join(names, ", ")
		} else {
			header += " : " + strings.Join(names, ", ")
		}
	}
	fmt.Fprintf(w, "%s {\n", header)
	for _, m := range ms {
		switch member := m.(type) {
		case *ast.PropertyMember:
			fmt.Fprintf(w, "\t%s var %s: %s\n", swiftVis(member.Vis), member.Name.Name, swiftTypes.Render(member.Type))
		case *ast.MethodMember:
			fmt.Fprintf(w, "\t%s func %s(%s)%s {\n", swiftVis(member.Vis), member.Name.Name,
				swiftParams(member.Params), swiftResult(member.ReturnType))
			scaffold.WriteIntents(w, "\t\t", "// TODO: ", scaffold.Intents(member.Intents))
			fmt.Fprint(w, "\t\tfatalError(\"not implemented\")\n\t}\n")
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// emitStruct writes a Swift struct with its properties and methods.
func (s swiftScaffolder) emitStruct(w io.Writer, name string, ms []ast.ClassMember) {
	fmt.Fprintf(w, "struct %s {\n", name)
	for _, m := range ms {
		switch member := m.(type) {
		case *ast.PropertyMember:
			fmt.Fprintf(w, "\t%s var %s: %s\n", swiftVis(member.Vis), member.Name.Name, swiftTypes.Render(member.Type))
		case *ast.MethodMember:
			fmt.Fprintf(w, "\t%s func %s(%s)%s {\n", swiftVis(member.Vis), member.Name.Name,
				swiftParams(member.Params), swiftResult(member.ReturnType))
			scaffold.WriteIntents(w, "\t\t", "// TODO: ", scaffold.Intents(member.Intents))
			fmt.Fprint(w, "\t\tfatalError(\"not implemented\")\n\t}\n")
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// emitProtocol writes a Swift protocol (interface) with property and method requirements.
func (s swiftScaffolder) emitProtocol(w io.Writer, name string, ms []ast.ClassMember) {
	fmt.Fprintf(w, "protocol %s {\n", name)
	for _, m := range ms {
		switch member := m.(type) {
		case *ast.PropertyMember:
			// Protocol properties must specify { get } or { get set }
			// We'll default to { get set } for var, { get } for let
			// Since we don't know mutability, we'll use { get }
			fmt.Fprintf(w, "\tvar %s: %s { get }\n", member.Name.Name, swiftTypes.Render(member.Type))
		case *ast.MethodMember:
			fmt.Fprintf(w, "\tfunc %s(%s)%s\n", member.Name.Name,
				swiftParams(member.Params), swiftResult(member.ReturnType))
		}
	}
	fmt.Fprint(w, "}\n\n")
}

// swiftParams renders a comma-separated "name: type" list, naming anonymous params
// positionally (arg0, arg1, ...). Swift requires parameter names for all params.
func swiftParams(params []*ast.Parameter) string {
	parts := make([]string, len(params))
	for i, p := range params {
		name := scaffold.ParamName(p, i)
		parts[i] = name + ": " + swiftTypes.Render(p.Type)
	}
	return strings.Join(parts, ", ")
}

// swiftResult renders a return type as " -> T" or "" when there is none.
func swiftResult(t ast.TypeRef) string {
	if t == nil {
		return ""
	}
	return " -> " + swiftTypes.Render(t)
}

// swiftVis renders a visibility as its Swift keyword.
// Swift has: public, private, internal (default), fileprivate, open
// We'll map: public -> public, private -> private, protected -> internal (closest match)
func swiftVis(v ast.Visibility) string {
	switch v {
	case ast.VisibilityPublic:
		return "public"
	case ast.VisibilityPrivate:
		return "private"
	case ast.VisibilityProtected:
		// Swift doesn't have protected, internal is the closest
		return "internal"
	default:
		return ""
	}
}
