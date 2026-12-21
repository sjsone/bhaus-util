package language

import (
	"fmt"
	goast "go/ast"
	"go/token"
	"strings"
)

// Fingerprints retain bodies even when deterministic design output is unchanged.
// Keys match contextual names in generated designs; receiver methods belong to
// the complete owning type, including methods declared in sibling source files.
func goDeclarationSources(pkg *goPackage) map[string]string {
	out := make(map[string]string)
	for _, file := range pkg.files {
		text := func(node goast.Node, doc *goast.CommentGroup) string {
			start := node.Pos()
			if doc != nil {
				start = doc.Pos()
			}
			return file.content[int(start)-1 : int(node.End())-1]
		}
		for _, declaration := range file.file.Decls {
			switch node := declaration.(type) {
			case *goast.GenDecl:
				if node.Tok == token.CONST {
					currentType := ""
					for _, item := range node.Specs {
						spec := item.(*goast.ValueSpec)
						if ident, ok := spec.Type.(*goast.Ident); ok {
							currentType = ident.Name
						}
						if currentType != "" && pkg.defined[currentType] {
							out[qualify(pkg.name, currentType)] += text(spec, spec.Doc)
						}
					}
					continue
				}
				if node.Tok != token.TYPE {
					continue
				}
				for _, item := range node.Specs {
					spec := item.(*goast.TypeSpec)
					out[qualify(pkg.name, spec.Name.Name)] += text(spec, typeDoc(node, spec))
				}
			case *goast.FuncDecl:
				name := qualify(pkg.name, receiverName(node.Recv))
				if node.Recv == nil {
					name = packagePrefix(pkg.name) + "/" + memberName(node.Name.Name)
				}
				out[name] += text(node, node.Doc)
			}
		}
	}
	return out
}

func phpDeclarationSources(file *phpSource) map[string]string {
	out := make(map[string]string)
	for _, decl := range file.decls {
		name := phpDesignName(decl.namespace, decl.name)
		out[name] += decl.source
		for _, call := range decl.staticFuncs {
			out[name+"/"+memberName(call.name)] += decl.source
		}
	}
	prefix := ""
	if file.namespace != "" {
		prefix = strings.TrimSuffix(phpDesignName(file.namespace, ""), "/Value") + "/"
	}
	for _, call := range file.functions {
		out[prefix+memberName(call.name)] += call.source
	}
	return out
}

func swiftFingerprint(tokens []swiftToken, comments []string) string {
	var b strings.Builder
	fmt.Fprintln(&b, comments)
	for _, token := range tokens {
		fmt.Fprintf(&b, "%d:%s\n", token.kind, token.text)
	}
	return b.String()
}

func swiftDeclarationSources(design *swiftDesign, files []*swiftSource, world *swiftWorld) map[string]string {
	out := make(map[string]string)
	for _, decl := range design.decls {
		source := decl.source
		for _, file := range files {
			for _, ext := range file.extensions {
				if swiftBaseTypeName(ext.name) == decl.name {
					source += ext.source
				}
			}
		}
		name := swiftDeclName(decl, world)
		out[name] += source
		for _, call := range decl.staticFuncs {
			out[name+"/"+memberName(call.name)] += source
		}
	}
	prefix := swiftFunctionPrefix(design.source.module, world)
	if prefix != "" {
		prefix += "/"
	}
	for _, call := range design.functions {
		out[prefix+memberName(call.name)] += call.source
	}
	return out
}
