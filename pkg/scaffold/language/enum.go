package language

import (
	"fmt"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
)

func enumFile(language string, decl *ast.EnumDecl) *scaffold.GeneratedFile {
	var b strings.Builder
	name := decl.Name.Simple()
	var path string
	switch language {
	case "php":
		ns, _, file := phpNamespaceAndPath(decl.Name)
		path = file
		b.WriteString(phpHeader(ns, nil))
		fmt.Fprintf(&b, "enum %s {\n", name)
		for _, c := range decl.Cases {
			fmt.Fprintf(&b, "    case %s;\n", c.Name.Name)
		}
		b.WriteString("}\n")
	case "swift":
		_, _, path = swiftFileInfo(decl.Name)
		fmt.Fprintf(&b, "public enum %s {\n", name)
		for _, c := range decl.Cases {
			fmt.Fprintf(&b, "    case %s\n", c.Name.Name)
		}
		b.WriteString("}\n")
	case "typescript":
		path = decl.Name.String() + ".ts"
		fmt.Fprintf(&b, "export type %s = ", name)
		for i, c := range decl.Cases {
			if i > 0 {
				b.WriteString(" | ")
			}
			fmt.Fprintf(&b, "%q", c.Name.Name)
		}
		b.WriteString(";\n")
	case "go":
		pkg, _, file := goNamespaceAndPath(decl.Name)
		path = file
		b.WriteString((goScaffolder{}).emitHeader(pkg, nil))
		fmt.Fprintf(&b, "type %s string\n\nconst (\n", name)
		for _, c := range decl.Cases {
			fmt.Fprintf(&b, "    %s%s %s = %q\n", name, exportCase(c.Name.Name, true), name, c.Name.Name)
		}
		b.WriteString(")\n")
	}
	return &scaffold.GeneratedFile{Path: path, Content: b.String()}
}
