package language

import (
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

// TypeScript files are separate modules. Index generated types so references can import the correct module, even when several namespaces use the same name.
type tsDeclarations struct {
	full   map[string]*ast.QualifiedName
	simple map[string][]*ast.QualifiedName
}

func newTSDeclarations(decls []ast.Decl) *tsDeclarations {
	index := &tsDeclarations{
		full: make(map[string]*ast.QualifiedName), simple: make(map[string][]*ast.QualifiedName),
	}
	for _, decl := range decls {
		var name *ast.QualifiedName
		switch n := decl.(type) {
		case *ast.EnumDecl:
			name = n.Name
		case *ast.ClassDecl:
			name = n.Name
		case *ast.StructDecl:
			name = n.Name
		case *ast.ProtocolDecl:
			name = n.Name
		default:
			continue
		}
		index.full[name.String()] = name
		index.simple[name.Simple()] = append(index.simple[name.Simple()], name)
	}
	return index
}

type tsFile struct {
	name    *ast.QualifiedName
	index   *tsDeclarations
	imports map[string]string // qualified name -> local import alias
	used    map[string]bool
}

func newTSFile(name *ast.QualifiedName, index *tsDeclarations) *tsFile {
	return &tsFile{
		name: name, index: index, imports: make(map[string]string),
		used: map[string]bool{name.Simple(): true},
	}
}

func (r *tsFile) referenceName(name *ast.QualifiedName) string {
	full := name.String()
	if !name.IsPath() {
		local := strings.TrimSuffix(r.name.String(), r.name.Simple()) + full
		if _, ok := r.index.full[local]; ok {
			full = local
		} else if _, ok := r.index.full[full]; !ok {
			if matches := r.index.simple[full]; len(matches) == 1 {
				full = matches[0].String()
			}
		}
	}
	target, ok := r.index.full[full]
	if !ok || full == r.name.String() {
		// Unresolved and EXTERN types remain refinement work for the caller.
		return name.Simple()
	}
	if alias, ok := r.imports[full]; ok {
		return alias
	}
	alias := target.Simple()
	for suffix := 2; r.used[alias]; suffix++ {
		alias = target.Simple() + strconv.Itoa(suffix)
	}
	r.used[alias] = true
	r.imports[full] = alias
	return alias
}

func (r *tsFile) importHeader() string {
	fullNames := make([]string, 0, len(r.imports))
	for full := range r.imports {
		fullNames = append(fullNames, full)
	}
	sort.Strings(fullNames)
	var b strings.Builder
	for _, full := range fullNames {
		name := r.index.full[full].Simple()
		binding := name
		if alias := r.imports[full]; alias != name {
			binding += " as " + alias
		}
		// Both inputs are relative paths on the same volume, derived from qualified names. Rel cannot fail for these inputs.
		relative, _ := filepath.Rel(filepath.FromSlash(path.Dir(r.name.String())), filepath.FromSlash(full))
		relative = filepath.ToSlash(relative)
		if !strings.HasPrefix(relative, "../") {
			relative = "./" + relative
		}
		fmt.Fprintf(&b, "import { %s } from %q;\n", binding, relative)
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	return b.String()
}

// Keep the shared primitive mappings while resolving names within this module, including names nested in compound types.
func (r *tsFile) renderType(t ast.TypeRef) string {
	switch n := t.(type) {
	case *ast.NamedType:
		return r.referenceName(n.Name)
	case *ast.ArrayType:
		return fmt.Sprintf(tsTypes.Array, r.renderType(n.Elem))
	case *ast.IterableType:
		return fmt.Sprintf(tsTypes.Iterable, r.renderType(n.Elem))
	case *ast.OptionalType:
		return fmt.Sprintf(tsTypes.Optional, r.renderType(n.Inner))
	case *ast.UnionType:
		return fmt.Sprintf(tsTypes.Union, r.renderType(n.Left), r.renderType(n.Right))
	default:
		return tsTypes.Render(t)
	}
}
