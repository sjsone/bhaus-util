package language

import (
	"context"
	"fmt"
	goast "go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"iter"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/iancoleman/strcase"
	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/syntax"
)

func init() { importer.Register(goImporter{}) }

// goImporter extracts one BHaus document per Go package using the standard Go AST.
type goImporter struct{}

func (goImporter) Language() string     { return "go" }
func (goImporter) Extensions() []string { return []string{".go"} }

type parsedGoFile struct {
	content string
	path    string
	file    *goast.File
	imports map[string]string
}

type goPackage struct {
	dir      string
	name     string
	files    []parsedGoFile
	defined  map[string]bool
	externs  map[string]string
	includes map[string]bool
}

type goStruct struct {
	name       string
	fields     []goField
	methods    []goMethod
	implements []string
	comments   []string
}

type goField struct {
	name       string
	visibility string
	typeName   string
	comments   []string
}

type goMethod struct {
	name       string
	visibility string
	params     string
	result     string
	intents    []string
	shape      string
	comments   []string
}

type goProtocol struct {
	name     string
	methods  []goMethod
	comments []string
}

type goFunction struct {
	name     string
	params   string
	result   string
	intents  []string
	comments []string
}

type goExtern struct {
	name    string
	comment string
}

func (goImporter) Import(sources []importer.SourceFile) (importer.Result, error) {
	return (goImporter{}).ImportWithOptions(sources, importer.Options{})
}

func (goImporter) ImportWithOptions(sources []importer.SourceFile, options importer.Options) (importer.Result, error) {
	return importer.Collect((goImporter{}).Stream(context.Background(), sources, options))
}

func (goImporter) Stream(ctx context.Context, sources []importer.SourceFile, options importer.Options) iter.Seq2[importer.Event, error] {
	return func(yield func(importer.Event, error) bool) {
		options := options.WithContext(ctx)
		if err := ctx.Err(); err != nil {
			yield(importer.Event{}, err)
			return
		}
		sorted := append([]importer.SourceFile(nil), sources...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

		packages := make(map[string]*goPackage)
		for _, source := range sorted {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			if filepath.Ext(source.Path) != ".go" || strings.HasSuffix(source.Path, "_test.go") || isGeneratedGo(source.Content) {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), source.Path, source.Content, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				yield(importer.Event{}, fmt.Errorf("parsing %s: %w", source.Path, err))
				return
			}
			dir := filepath.ToSlash(filepath.Dir(source.Path))
			if dir == "" {
				dir = "."
			}
			key := dir + "\x00" + file.Name.Name
			pkg := packages[key]
			if pkg == nil {
				pkg = &goPackage{
					dir: dir, name: file.Name.Name,
					defined: make(map[string]bool), externs: make(map[string]string), includes: make(map[string]bool),
				}
				packages[key] = pkg
			}
			pkg.files = append(pkg.files, parsedGoFile{content: source.Content, path: source.Path, file: file, imports: goImports(file)})
		}

		keys := make([]string, 0, len(packages))
		packagePaths := make(map[string]string)
		for key, pkg := range packages {
			keys = append(keys, key)
			path := strings.ToLower(pkg.name) + ".bhaus"
			if pkg.dir != "." {
				path = filepath.ToSlash(filepath.Join(pkg.dir, path))
			}
			if _, exists := packagePaths[pkg.name]; exists {
				packagePaths[pkg.name] = ""
			} else {
				packagePaths[pkg.name] = path
			}
			collectDefinedTypes(pkg)
		}
		sort.Strings(keys)

		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			pkg := packages[key]
			path := goOutputPath(pkg)
			content := renderGoPackage(pkg, packagePaths, options)
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			if strings.TrimSpace(content) == "VERSION "+syntax.CurrentVersion {
				if !yield(importer.Event{Skipped: &importer.SkippedFile{Path: path, Reason: fmt.Sprintf("package %s has no importable declarations", pkg.name)}}, nil) {
					return
				}
				continue
			}
			file := importer.GeneratedFile{Path: path, Content: content, Sources: goDeclarationSources(pkg)}
			if !yield(importer.Event{File: &file}, nil) {
				return
			}
		}

	}
}

func goOutputPath(pkg *goPackage) string {
	path := strings.ToLower(pkg.name) + ".bhaus"
	if pkg.dir != "." {
		path = filepath.ToSlash(filepath.Join(pkg.dir, path))
	}
	return path
}

func isGeneratedGo(content string) bool {
	lines := strings.Split(content, "\n")
	if len(lines) > 10 {
		lines = lines[:10]
	}
	for _, line := range lines {
		if strings.Contains(line, "Code generated") && strings.Contains(line, "DO NOT EDIT") {
			return true
		}
	}
	return false
}

func goImports(file *goast.File) map[string]string {
	imports := make(map[string]string)
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := filepath.Base(path)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			imports[name] = filepath.Base(path)
		}
	}
	return imports
}

func collectDefinedTypes(pkg *goPackage) {
	for _, source := range pkg.files {
		for _, decl := range source.file.Decls {
			gen, ok := decl.(*goast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, item := range gen.Specs {
				spec := item.(*goast.TypeSpec)
				if goast.IsExported(spec.Name.Name) {
					pkg.defined[spec.Name.Name] = true
				}
			}
		}
	}
}

func renderGoPackage(pkg *goPackage, packagePaths map[string]string, options importer.Options) string {
	structs := make(map[string]*goStruct)
	var structOrder []string
	var protocols []goProtocol
	var functions []goFunction
	var aliases []goExtern
	var importedEnums []string
	enums := goEnumValues(pkg)

	for _, source := range pkg.files {
		for _, decl := range source.file.Decls {
			switch node := decl.(type) {
			case *goast.GenDecl:
				if node.Tok != token.TYPE {
					continue
				}
				for _, item := range node.Specs {
					spec := item.(*goast.TypeSpec)
					if !goast.IsExported(spec.Name.Name) {
						continue
					}
					switch typ := spec.Type.(type) {
					case *goast.StructType:
						st := &goStruct{name: spec.Name.Name, comments: ordinaryCommentLines(typeDoc(node, spec))}
						st.fields = renderGoFields(pkg, source.imports, packagePaths, spec.Name.Name, typ.Fields)
						structs[spec.Name.Name] = st
						structOrder = append(structOrder, spec.Name.Name)
					case *goast.InterfaceType:
						protocols = append(protocols, renderGoProtocol(pkg, source.imports, packagePaths, spec.Name.Name, typ, typeDoc(node, spec)))
					default:
						comment := fmt.Sprintf("Go type %s has no direct BHaus representation.", spec.Name.Name)
						if values := enums[spec.Name.Name]; len(values) > 0 {
							var enum strings.Builder
							renderImportedEnum(&enum, qualify(pkg.name, spec.Name.Name), values)
							importedEnums = append(importedEnums, enum.String())
							continue
						}
						aliases = append(aliases, goExtern{
							name: qualify(pkg.name, spec.Name.Name), comment: comment,
						})
					}
				}
			case *goast.FuncDecl:
				if node.Recv != nil {
					continue
				}
				if !goast.IsExported(node.Name.Name) || isGoConstructor(node) {
					continue
				}
				functions = append(functions, renderGoFunction(pkg, source.imports, packagePaths, source.file.Comments, node, options.ResolverFor(goOutputPath(pkg), packagePrefix(pkg.name)+"/"+memberName(node.Name.Name))))
			}
		}
	}
	// Attach methods after every type has been collected. Go permits methods and their receiver type to live in different files in either lexical order.
	for _, source := range pkg.files {
		for _, decl := range source.file.Decls {
			fn, ok := decl.(*goast.FuncDecl)
			if !ok || fn.Recv == nil {
				continue
			}
			if st := structs[receiverName(fn.Recv)]; st != nil {
				st.methods = append(st.methods, renderGoMethod(pkg, source.imports, packagePaths, source.file.Comments, fn, options.ResolverFor(goOutputPath(pkg), qualify(pkg.name, st.name))))
			}
		}
	}
	for _, name := range structOrder {
		st := structs[name]
		st.fields = fieldsWithoutMethodCollisions(st.fields, st.methods)
		for _, protocol := range protocols {
			if implementsProtocol(st.methods, protocol.methods) {
				st.implements = append(st.implements, qualify(pkg.name, protocol.name))
			}
		}
	}

	var b strings.Builder
	b.WriteString("VERSION " + syntax.CurrentVersion + "\n")
	includes := make([]string, 0, len(pkg.includes))
	for include := range pkg.includes {
		includes = append(includes, include)
	}
	sort.Strings(includes)
	for _, include := range includes {
		fmt.Fprintf(&b, "INCLUDE %s\n", include)
	}

	externs := append([]goExtern(nil), aliases...)
	for name, comment := range pkg.externs {
		externs = append(externs, goExtern{name: name, comment: comment})
	}
	sort.Slice(externs, func(i, j int) bool { return externs[i].name < externs[j].name })
	seenExtern := make(map[string]bool)
	for _, ext := range externs {
		if seenExtern[ext.name] {
			continue
		}
		seenExtern[ext.name] = true
		fmt.Fprintf(&b, "\n# %s\nEXTERN %s\n", ext.comment, ext.name)
	}

	for _, enum := range importedEnums {
		b.WriteString(enum)
	}
	for _, name := range structOrder {
		st := structs[name]
		kind := "STRUCT"
		if len(st.methods) > 0 {
			kind = "CLASS"
		}
		b.WriteString("\n")
		renderComments(&b, "", st.comments)
		fmt.Fprintf(&b, "%s %s", kind, qualify(pkg.name, st.name))
		if len(st.implements) > 0 {
			fmt.Fprintf(&b, " IMPLEMENTS %s", strings.Join(st.implements, ", "))
		}
		b.WriteString(":\n")
		for _, field := range st.fields {
			renderComments(&b, "    ", field.comments)
			fmt.Fprintf(&b, "    %s %s: %s\n", field.visibility, field.name, field.typeName)
		}
		for _, method := range st.methods {
			renderMethod(&b, method)
		}
	}
	for _, protocol := range protocols {
		b.WriteString("\n")
		renderComments(&b, "", protocol.comments)
		fmt.Fprintf(&b, "PROTOCOL %s:\n", qualify(pkg.name, protocol.name))
		for _, method := range protocol.methods {
			renderMethod(&b, method)
		}
	}
	for _, function := range functions {
		b.WriteString("\n")
		renderComments(&b, "", function.comments)
		fmt.Fprintf(&b, "FUNCTION %s/%s(%s)%s\n", packagePrefix(pkg.name), function.name, function.params, resultSuffix(function.result))
		for _, intent := range function.intents {
			fmt.Fprintf(&b, "    > %s\n", intent)
		}
	}
	return b.String()
}

func typeDoc(decl *goast.GenDecl, spec *goast.TypeSpec) *goast.CommentGroup {
	if spec.Doc != nil {
		return spec.Doc
	}
	return decl.Doc
}

func isGoConstructor(fn *goast.FuncDecl) bool {
	if !strings.HasPrefix(fn.Name.Name, "New") || len(fn.Name.Name) <= len("New") || fn.Type.Results == nil {
		return false
	}
	want := strings.TrimPrefix(fn.Name.Name, "New")
	for _, field := range fn.Type.Results.List {
		expr := field.Type
		if star, ok := expr.(*goast.StarExpr); ok {
			expr = star.X
		}
		if ident, ok := expr.(*goast.Ident); ok && ident.Name == want {
			return true
		}
	}
	return false
}

func goEnumValues(pkg *goPackage) map[string][]string {
	values := make(map[string][]string)
	for _, source := range pkg.files {
		for _, decl := range source.file.Decls {
			gen, ok := decl.(*goast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			currentType := ""
			for _, item := range gen.Specs {
				spec := item.(*goast.ValueSpec)
				if ident, ok := spec.Type.(*goast.Ident); ok {
					currentType = ident.Name
				}
				if currentType == "" || !pkg.defined[currentType] {
					continue
				}
				for _, name := range spec.Names {
					value := strings.TrimPrefix(name.Name, currentType)
					if value == "" {
						value = name.Name
					}
					values[currentType] = append(values[currentType], memberName(value))
				}
			}
		}
	}
	return values
}

func renderGoFields(pkg *goPackage, imports map[string]string, packagePaths map[string]string, owner string, fields *goast.FieldList) []goField {
	var out []goField
	if fields == nil {
		return out
	}
	for _, field := range fields.List {
		if len(field.Names) == 0 {
			name := embeddedName(field.Type)
			if name == "" {
				continue
			}
			out = append(out, goField{
				name: memberName(name), visibility: visibility(name),
				typeName: renderGoType(pkg, imports, packagePaths, field.Type, owner+name), comments: fieldComments(field),
			})
			continue
		}
		for _, name := range field.Names {
			out = append(out, goField{
				name:       memberName(name.Name),
				visibility: visibility(name.Name),
				typeName:   renderGoType(pkg, imports, packagePaths, field.Type, owner+name.Name),
				comments:   fieldComments(field),
			})
		}
	}
	return out
}

func renderGoProtocol(pkg *goPackage, imports map[string]string, packagePaths map[string]string, name string, typ *goast.InterfaceType, doc *goast.CommentGroup) goProtocol {
	protocol := goProtocol{name: name, comments: ordinaryCommentLines(doc)}
	if typ.Methods == nil {
		return protocol
	}
	for _, field := range typ.Methods.List {
		fn, ok := field.Type.(*goast.FuncType)
		if !ok || len(field.Names) == 0 {
			continue
		}
		for _, methodName := range field.Names {
			documentation := combinedDocumentation(field.Doc, nil, nil, methodName.Name, fn.Results != nil, nil)
			protocol.methods = append(protocol.methods, goMethod{
				name:       memberName(methodName.Name),
				visibility: visibility(methodName.Name),
				params:     renderGoParams(pkg, imports, packagePaths, methodName.Name, fn.Params),
				result:     renderGoResults(pkg, imports, packagePaths, methodName.Name, fn.Results),
				intents:    documentation.intents,
				shape:      renderGoMethodShape(pkg, imports, packagePaths, methodName.Name, fn),
				comments:   documentation.comments,
			})
		}
	}
	return protocol
}

func renderGoMethod(pkg *goPackage, imports map[string]string, packagePaths map[string]string, comments []*goast.CommentGroup, fn *goast.FuncDecl, resolver *importer.IntentResolver) goMethod {
	documentation := combinedDocumentation(fn.Doc, fn.Body, comments, fn.Name.Name, fn.Type.Results != nil, resolver)
	return goMethod{
		name:       memberName(fn.Name.Name),
		visibility: visibility(fn.Name.Name),
		params:     renderGoParams(pkg, imports, packagePaths, fn.Name.Name, fn.Type.Params),
		result:     renderGoResults(pkg, imports, packagePaths, fn.Name.Name, fn.Type.Results),
		intents:    documentation.intents,
		shape:      renderGoMethodShape(pkg, imports, packagePaths, fn.Name.Name, fn.Type),
		comments:   documentation.comments,
	}
}

func renderGoMethodShape(pkg *goPackage, imports map[string]string, packagePaths map[string]string, owner string, fn *goast.FuncType) string {
	var params []string
	if fn.Params != nil {
		for _, field := range fn.Params.List {
			typeName := renderGoType(pkg, imports, packagePaths, field.Type, owner+"Argument")
			count := len(field.Names)
			if count == 0 {
				count = 1
			}
			for range count {
				params = append(params, typeName)
			}
		}
	}
	return strings.Join(params, ",") + "->" + renderGoResults(pkg, imports, packagePaths, owner, fn.Results)
}

func implementsProtocol(methods, required []goMethod) bool {
	if len(required) == 0 {
		return false
	}
	for _, want := range required {
		found := false
		for _, method := range methods {
			if method.name == want.name && method.shape == want.shape {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func renderGoFunction(pkg *goPackage, imports map[string]string, packagePaths map[string]string, comments []*goast.CommentGroup, fn *goast.FuncDecl, resolver *importer.IntentResolver) goFunction {
	documentation := combinedDocumentation(fn.Doc, fn.Body, comments, fn.Name.Name, fn.Type.Results != nil, resolver)
	return goFunction{
		name:     memberName(fn.Name.Name),
		params:   renderGoParams(pkg, imports, packagePaths, fn.Name.Name, fn.Type.Params),
		result:   renderGoResults(pkg, imports, packagePaths, fn.Name.Name, fn.Type.Results),
		intents:  documentation.intents,
		comments: documentation.comments,
	}
}

func renderMethod(b *strings.Builder, method goMethod) {
	renderComments(b, "    ", method.comments)
	fmt.Fprintf(b, "    %s %s(%s)%s\n", method.visibility, method.name, method.params, resultSuffix(method.result))
	for _, intent := range method.intents {
		fmt.Fprintf(b, "        > %s\n", intent)
	}
}

func renderGoParams(pkg *goPackage, imports map[string]string, packagePaths map[string]string, owner string, list *goast.FieldList) string {
	if list == nil {
		return ""
	}
	var params []string
	for _, field := range list.List {
		typeName := renderGoType(pkg, imports, packagePaths, field.Type, owner+"Argument")
		if len(field.Names) == 0 {
			params = append(params, typeName)
			continue
		}
		for _, name := range field.Names {
			paramName := memberName(name.Name)
			if paramName == "" || paramName == "_" {
				params = append(params, typeName)
			} else {
				params = append(params, paramName+": "+typeName)
			}
		}
	}
	return strings.Join(params, ", ")
}

func renderGoResults(pkg *goPackage, imports map[string]string, packagePaths map[string]string, owner string, list *goast.FieldList) string {
	if list == nil || len(list.List) == 0 {
		return ""
	}
	var results []goast.Expr
	for _, field := range list.List {
		count := len(field.Names)
		if count == 0 {
			count = 1
		}
		for range count {
			results = append(results, field.Type)
		}
	}
	var values []goast.Expr
	hasError := false
	for _, result := range results {
		if ident, ok := result.(*goast.Ident); ok && ident.Name == "error" {
			hasError = true
			continue
		}
		values = append(values, result)
	}
	if len(values) == 0 {
		if hasError {
			return "Boolean"
		}
		return ""
	}
	rendered := renderGoType(pkg, imports, packagePaths, values[0], owner+"Result")
	if hasError && rendered != "Boolean" && !strings.HasPrefix(rendered, "?") {
		rendered = "?" + rendered
	}
	if len(values) > 1 {
		name := qualify(pkg.name, owner+"Result")
		pkg.externs[name] = fmt.Sprintf("%s represents the multiple values returned by Go function %s.", name, owner)
		return name
	}
	return rendered
}

func renderGoType(pkg *goPackage, imports map[string]string, packagePaths map[string]string, expr goast.Expr, hint string) string {
	switch typ := expr.(type) {
	case *goast.Ident:
		switch typ.Name {
		case "string":
			return "String"
		case "bool":
			return "Boolean"
		case "int", "int8", "int16", "int32", "int64":
			return "Integer"
		case "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "byte":
			return "UnsignedInteger"
		case "float32", "float64":
			return "Float"
		case "rune":
			return "Character"
		case "any", "interface{}":
			name := "Go/Any"
			pkg.externs[name] = "Go any may contain values of different concrete types."
			return name
		case "error":
			return "Boolean"
		default:
			if pkg.defined[typ.Name] {
				return qualify(pkg.name, typ.Name)
			}
			name := qualify(pkg.name, typ.Name)
			pkg.externs[name] = fmt.Sprintf("Go type %s is referenced but not defined in the imported source.", typ.Name)
			return name
		}
	case *goast.StarExpr:
		inner := renderGoType(pkg, imports, packagePaths, typ.X, hint)
		if strings.HasPrefix(inner, "?") {
			return inner
		}
		return "?" + inner
	case *goast.ArrayType:
		if typ.Len == nil {
			return "Array[" + renderGoType(pkg, imports, packagePaths, typ.Elt, hint+"Item") + "]"
		}
		return "Array[" + renderGoType(pkg, imports, packagePaths, typ.Elt, hint+"Item") + "]"
	case *goast.Ellipsis:
		return "Array[" + renderGoType(pkg, imports, packagePaths, typ.Elt, hint+"Item") + "]"
	case *goast.MapType:
		name := qualify(pkg.name, exportedName(hint)+"MapEntry")
		pkg.externs[name] = fmt.Sprintf("%s represents entries of a Go map, which BHaus does not model directly.", name)
		return "Array[" + name + "]"
	case *goast.SelectorExpr:
		qualifier := "External"
		targetPackage := qualifier
		if ident, ok := typ.X.(*goast.Ident); ok {
			qualifier = ident.Name
			targetPackage = qualifier
			if imported, ok := imports[qualifier]; ok {
				targetPackage = imported
			}
		}
		nameQualifier := qualifier
		if packagePaths[targetPackage] != "" {
			nameQualifier = targetPackage
		}
		name := qualify(nameQualifier, typ.Sel.Name)
		if target := packagePaths[targetPackage]; target != "" {
			if include, err := filepath.Rel(pkg.dir, target); err == nil {
				pkg.includes[filepath.ToSlash(include)] = true
			}
		} else {
			pkg.externs[name] = fmt.Sprintf("Go type %s.%s is defined outside this design.", targetPackage, typ.Sel.Name)
		}
		return name
	case *goast.InterfaceType:
		name := "Go/Any"
		pkg.externs[name] = "Go interface{} may contain values of different concrete types."
		return name
	case *goast.ChanType, *goast.FuncType, *goast.StructType:
		name := qualify(pkg.name, exportedName(hint))
		pkg.externs[name] = fmt.Sprintf("%s represents an anonymous Go type with no direct BHaus representation.", name)
		return name
	case *goast.IndexExpr:
		return renderGoType(pkg, imports, packagePaths, typ.X, hint)
	case *goast.IndexListExpr:
		return renderGoType(pkg, imports, packagePaths, typ.X, hint)
	case *goast.ParenExpr:
		return renderGoType(pkg, imports, packagePaths, typ.X, hint)
	default:
		name := qualify(pkg.name, exportedName(hint))
		pkg.externs[name] = fmt.Sprintf("%s represents a Go type with no direct BHaus representation.", name)
		return name
	}
}

func receiverName(list *goast.FieldList) string {
	if list == nil || len(list.List) == 0 {
		return ""
	}
	expr := list.List[0].Type
	if star, ok := expr.(*goast.StarExpr); ok {
		expr = star.X
	}
	if index, ok := expr.(*goast.IndexExpr); ok {
		expr = index.X
	}
	if ident, ok := expr.(*goast.Ident); ok {
		return ident.Name
	}
	return ""
}

func embeddedName(expr goast.Expr) string {
	switch typ := expr.(type) {
	case *goast.Ident:
		return typ.Name
	case *goast.SelectorExpr:
		return typ.Sel.Name
	case *goast.StarExpr:
		return embeddedName(typ.X)
	case *goast.IndexExpr:
		return embeddedName(typ.X)
	}
	return ""
}

var sentenceBoundary = regexp.MustCompile(`[.!?]+[[:space:]]+`)

type goDocumentation struct {
	intents  []string
	comments []string
}

// combinedDocumentation combines explicit TODO, > and Intent contracts with doc-comment behavior and optional inference. Other doc text remains a BHaus comment; unmarked body comments do not become explicit contracts.
func combinedDocumentation(doc *goast.CommentGroup, body *goast.BlockStmt, groups []*goast.CommentGroup, subject string, returns bool, resolver *importer.IntentResolver) goDocumentation {
	var explicit []string
	explicit = append(explicit, markedIntents(doc)...)
	if body != nil {
		for _, group := range groups {
			if group.Pos() > body.Lbrace && group.End() < body.Rbrace {
				explicit = append(explicit, markedIntents(group)...)
			}
		}
	}

	var derived []string
	var comments []string
	text := ordinaryCommentText(doc)
	for _, sentence := range sentenceBoundary.Split(text, -1) {
		if intent := derivedImperativeIntent(sentence, subject, returns); intent != "" {
			derived = append(derived, intent)
		} else if comment := strings.TrimSpace(sentence); comment != "" {
			comments = append(comments, strings.TrimRight(comment, ".!?"))
		}
	}

	combined := make([]string, 0, 3)
	seen := make(map[string]bool)
	add := func(values []string, normalize bool) {
		for _, value := range values {
			intent := strings.TrimSpace(value)
			if normalize {
				intent = imperativeIntent(value, subject, returns)
			}
			key := strings.ToLower(strings.TrimSpace(intent))
			if intent == "" || seen[key] || len(combined) == 3 {
				continue
			}
			seen[key] = true
			combined = append(combined, intent)
		}
	}
	add(explicit, true)
	add(derived, false)
	if resolver != nil && body != nil && len(combined) < 3 {
		inferred := inferGoIntents(body, resolver)
		add(inferred, false)
	}
	return goDocumentation{intents: combined, comments: comments}
}

func inferGoIntents(body *goast.BlockStmt, resolver *importer.IntentResolver) []string {
	var source strings.Builder
	if err := format.Node(&source, token.NewFileSet(), body); err != nil {
		return nil
	}
	bodyText := source.String()
	intents, err := resolver.Resolve(&bodyText)
	if err != nil {
		return nil
	}
	return intents
}

func ordinaryCommentLines(group *goast.CommentGroup) []string {
	var comments []string
	for _, line := range goCommentLines(group) {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if trimmed == "" || strings.HasPrefix(lower, "todo:") || strings.HasPrefix(lower, "intent:") || strings.HasPrefix(trimmed, ">") {
			continue
		}
		comments = append(comments, trimmed)
	}
	return comments
}

func fieldComments(field *goast.Field) []string {
	comments := ordinaryCommentLines(field.Doc)
	comments = append(comments, ordinaryCommentLines(field.Comment)...)
	return comments
}

func renderComments(b *strings.Builder, indent string, comments []string) {
	for _, comment := range comments {
		fmt.Fprintf(b, "%s# %s\n", indent, comment)
	}
}

func markedIntents(group *goast.CommentGroup) []string {
	var intents []string
	for _, line := range goCommentLines(group) {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "todo:"):
			intents = append(intents, strings.TrimSpace(trimmed[len("TODO:"):]))
		case strings.HasPrefix(lower, "intent:"):
			intents = append(intents, strings.TrimSpace(trimmed[len("Intent:"):]))
		case strings.HasPrefix(trimmed, ">"):
			intents = append(intents, strings.TrimSpace(strings.TrimPrefix(trimmed, ">")))
		}
	}
	return intents
}

func ordinaryCommentText(group *goast.CommentGroup) string {
	var ordinary []string
	for _, line := range goCommentLines(group) {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if trimmed == "" || strings.HasPrefix(lower, "todo:") || strings.HasPrefix(lower, "intent:") || strings.HasPrefix(trimmed, ">") {
			continue
		}
		ordinary = append(ordinary, trimmed)
	}
	return strings.Join(ordinary, " ")
}

func goCommentLines(group *goast.CommentGroup) []string {
	if group == nil {
		return nil
	}
	var lines []string
	for _, comment := range group.List {
		text := comment.Text
		if strings.HasPrefix(text, "//") {
			lines = append(lines, strings.TrimSpace(strings.TrimPrefix(text, "//")))
			continue
		}
		text = strings.TrimPrefix(text, "/*")
		text = strings.TrimSuffix(text, "*/")
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*")))
		}
	}
	return lines
}

func imperativeIntent(text, subject string, returns bool) string {
	return normalizeImperativeIntent(text, subject, returns, false)
}

func derivedImperativeIntent(text, subject string, returns bool) string {
	return normalizeImperativeIntent(text, subject, returns, true)
}

func normalizeImperativeIntent(text, subject string, returns, requireVerb bool) string {
	text = strings.TrimSpace(text)
	text = strings.TrimRight(text, ".!?")
	if text == "" {
		return ""
	}
	for _, prefix := range []string{subject, "It", "This function", "This method"} {
		if prefix != "" && strings.HasPrefix(text, prefix+" ") {
			text = strings.TrimSpace(strings.TrimPrefix(text, prefix))
			break
		}
	}
	text = lowerFirst(text)
	word, rest, _ := strings.Cut(text, " ")
	verbs := map[string]string{
		"adds": "add", "appends": "append", "applies": "apply", "builds": "build", "caches": "cache",
		"calculates": "calculate", "checks": "check", "collects": "collect", "constructs": "construct",
		"contains": "contain", "converts": "convert", "copies": "copy", "creates": "create", "dispatches": "dispatch",
		"decrements": "decrement",
		"does":       "do", "drops": "drop", "errors": "return an error", "excludes": "exclude", "extracts": "extract", "filters": "filter",
		"finds": "find", "forces": "force", "handles": "handle", "has": "have",
		"increments": "increment",
		"includes":   "include", "keeps": "keep", "lists": "list", "loads": "load", "maps": "map",
		"matches": "match", "normalizes": "normalize", "parses": "parse", "performs": "perform",
		"prints": "print", "publishes": "publish", "rebuilds": "rebuild", "registers": "register",
		"releases": "release", "removes": "remove", "renders": "render", "reports": "report",
		"recurses": "recurse", "resolves": "resolve", "returns": "return", "runs": "run", "skips": "skip",
		"splits": "split", "starts": "start", "traverses": "traverse", "turns": "turn", "calls": "call",
		"toggles": "toggle", "unwraps": "unwrap", "validates": "validate", "walks": "walk", "writes": "write",
	}
	recognized := false
	if word == "is" && returns {
		word = "return"
		recognized = true
	} else if imperative, ok := verbs[word]; ok {
		word = imperative
		recognized = true
	} else {
		imperatives := map[string]bool{
			"add": true, "apply": true, "build": true, "cache": true, "calculate": true,
			"check": true, "collect": true, "construct": true, "convert": true, "copy": true,
			"create": true, "dispatch": true, "do": true, "drop": true, "extract": true,
			"decrement": true,
			"filter":    true, "find": true, "force": true, "handle": true, "keep": true,
			"increment": true,
			"list":      true, "load": true, "map": true, "match": true, "normalize": true,
			"parse": true, "perform": true, "persist": true, "print": true, "publish": true,
			"read": true, "rebuild": true, "recurse": true, "register": true, "reject": true,
			"release": true, "remove": true, "render": true, "report": true, "require": true,
			"resolve": true, "return": true, "run": true, "skip": true, "split": true,
			"start": true, "sum": true, "toggle": true, "traverse": true, "turn": true, "unwrap": true,
			"use": true, "validate": true, "walk": true, "write": true,
		}
		recognized = imperatives[word]
	}
	if requireVerb && !recognized {
		return ""
	}
	if rest == "" {
		return word
	}
	return normalizeFollowingVerbs(word+" "+rest, verbs)
}

func normalizeFollowingVerbs(text string, verbs map[string]string) string {
	words := strings.Fields(text)
	for i := 1; i < len(words); i++ {
		previous := strings.Trim(strings.ToLower(words[i-1]), ",.;:!?()[]{}\"'`")
		if previous != "and" && previous != "or" && previous != "then" {
			continue
		}
		prefixLen := len(words[i]) - len(strings.TrimLeft(words[i], "([{\"'`"))
		suffixLen := len(words[i]) - len(strings.TrimRight(words[i], ",.;:!?)]}\"'`"))
		end := len(words[i]) - suffixLen
		if prefixLen >= end {
			continue
		}
		bare := words[i][prefixLen:end]
		if imperative, ok := verbs[strings.ToLower(bare)]; ok {
			words[i] = words[i][:prefixLen] + imperative + words[i][end:]
		}
	}
	return strings.Join(words, " ")
}

func qualify(pkg, name string) string { return packagePrefix(pkg) + "/" + exportedName(name) }

func packagePrefix(pkg string) string { return strcase.ToCamel(pkg) }

func exportedName(name string) string {
	if name == "" {
		return "Value"
	}
	r, size := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(r)) + name[size:]
}

func memberName(name string) string {
	if name == "_" {
		return name
	}
	return strcase.ToLowerCamel(name)
}

func lowerFirst(value string) string {
	if value == "" {
		return value
	}
	r, size := utf8.DecodeRuneInString(value)
	return string(unicode.ToLower(r)) + value[size:]
}

func visibility(name string) string {
	if goast.IsExported(name) {
		return "PUBLIC"
	}
	return "PRIVATE"
}

func resultSuffix(result string) string {
	if result == "" {
		return ""
	}
	return ": " + result
}

func fieldsWithoutMethodCollisions(fields []goField, methods []goMethod) []goField {
	methodNames := make(map[string]bool, len(methods))
	for _, method := range methods {
		methodNames[method.name] = true
	}
	out := fields[:0]
	for _, field := range fields {
		if !methodNames[field.name] {
			out = append(out, field)
		}
	}
	return out
}
