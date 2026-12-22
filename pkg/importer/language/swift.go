package language

import (
	"context"
	"fmt"
	"iter"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/syntax"
)

func init() { importer.Register(swiftImporter{}) }

// swiftImporter extracts declarations from Swift and SwiftUI source without
// requiring a Swift toolchain at runtime. The lexer keeps strings and comments
// out of the structural token stream, and the parser balances every delimiter;
// this makes declaration discovery independent of source formatting.
type swiftImporter struct{}

func (swiftImporter) Language() string     { return "swift" }
func (swiftImporter) Extensions() []string { return []string{".swift"} }

type swiftTokenKind uint8

const (
	swiftIdentifier swiftTokenKind = iota
	swiftNumber
	swiftString
	swiftSymbol
	swiftComment
)

type swiftToken struct {
	kind       swiftTokenKind
	text       string
	start, end int
	// newlineBefore lets the parser recognize Swift's implicit statement
	// boundaries without turning newlines inside expressions into tokens.
	newlineBefore bool
}

type swiftSource struct {
	path       string
	outputPath string
	module     string
	tokens     []swiftToken
	decls      []*swiftDecl
	functions  []swiftCallable
	extensions []swiftExtension
}

type swiftDecl struct {
	source       string
	kind         string
	name         string
	access       string
	comments     []string
	inherits     []string
	properties   []swiftProperty
	methods      []swiftCallable
	staticFuncs  []swiftCallable
	enumCases    []string
	outputPath   string
	module       string
	sourceStruct bool
}

type swiftExtension struct {
	source      string
	name        string
	inherits    []string
	properties  []swiftProperty
	methods     []swiftCallable
	staticFuncs []swiftCallable
}

type swiftProperty struct {
	name       string
	access     string
	typeSource string
	comments   []string
	computed   bool
}

type swiftCallable struct {
	source       string
	name         string
	access       string
	params       []swiftParameter
	resultSource string
	throws       bool
	comments     []string
	intents      []string
	isStatic     bool
	isOverride   bool
}

type swiftParameter struct {
	label      string
	typeSource string
}

type swiftDesign struct {
	source       *swiftSource
	decls        []*swiftDecl
	functions    []swiftCallable
	externs      map[string]string
	includes     map[string]bool
	usedExternal map[string]string
}

type swiftWorld struct {
	declared       map[string]*swiftDecl
	protocols      map[string]bool
	modules        map[string]bool
	multipleModule bool
	externOwner    map[string]string
}

func (swiftImporter) Import(sources []importer.SourceFile) (importer.Result, error) {
	return importer.Collect((swiftImporter{}).Stream(context.Background(), sources, importer.Options{}))
}

func (swiftImporter) Stream(ctx context.Context, sources []importer.SourceFile, _ importer.Options) iter.Seq2[importer.Event, error] {
	return func(yield func(importer.Event, error) bool) {
		if err := ctx.Err(); err != nil {
			yield(importer.Event{}, err)
			return
		}
		sorted := append([]importer.SourceFile(nil), sources...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

		var parsed []*swiftSource
		for _, source := range sorted {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			if strings.ToLower(filepath.Ext(source.Path)) != ".swift" || isIgnoredSwiftPath(source.Path) || isGeneratedSwift(source.Content) {
				continue
			}
			tokens, err := lexSwift(source.Content)
			if err != nil {
				yield(importer.Event{}, fmt.Errorf("parsing %s: %w", source.Path, err))
				return
			}
			if err := validateSwiftDelimiters(tokens); err != nil {
				yield(importer.Event{}, fmt.Errorf("parsing %s: %w", source.Path, err))
				return
			}
			file := &swiftSource{
				path:       filepath.ToSlash(source.Path),
				outputPath: swiftOutputPath(source.Path),
				module:     swiftModule(source.Path),
				tokens:     tokens,
			}
			parser := swiftParser{tokens: tokens}
			file.decls, file.functions, file.extensions = parser.parseFile()
			for _, decl := range file.decls {
				decl.outputPath = file.outputPath
				decl.module = file.module
			}
			parsed = append(parsed, file)
		}

		world := buildSwiftWorld(parsed)
		attachSwiftExtensions(parsed, world)
		designs := make([]*swiftDesign, 0, len(parsed))
		for _, source := range parsed {
			design := &swiftDesign{
				source: source, decls: source.decls, functions: source.functions,
				externs: make(map[string]string), includes: make(map[string]bool), usedExternal: make(map[string]string),
			}
			collectSwiftDesignTypes(design, world)
			designs = append(designs, design)
		}
		assignSwiftExternOwners(designs, world)

		for _, design := range designs {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			content := renderSwiftDesign(design, world)
			path := design.source.outputPath
			if strings.TrimSpace(content) == "VERSION "+syntax.CurrentVersion {
				if !yield(importer.Event{Skipped: &importer.SkippedFile{Path: path, Reason: "Swift file has no importable declarations"}}, nil) {
					return
				}
				continue
			}
			file := importer.GeneratedFile{Path: path, Content: content, Sources: swiftDeclarationSources(design, parsed, world)}
			if !yield(importer.Event{File: &file}, nil) {
				return
			}
		}

	}
}

func isIgnoredSwiftPath(path string) bool {
	path = filepath.ToSlash(path)
	base := filepath.Base(path)
	if strings.HasSuffix(base, "Tests.swift") || strings.HasSuffix(base, "Test.swift") {
		return true
	}
	for _, part := range strings.Split(path, "/") {
		if part == "Tests" || part == "UITests" || strings.HasSuffix(part, "Tests") {
			return true
		}
	}
	return false
}

func isGeneratedSwift(content string) bool {
	lines := strings.Split(content, "\n")
	if len(lines) > 12 {
		lines = lines[:12]
	}
	header := strings.ToLower(strings.Join(lines, "\n"))
	return (strings.Contains(header, "generated") || strings.Contains(header, "autogenerated")) &&
		(strings.Contains(header, "do not edit") || strings.Contains(header, "don't edit"))
}

func swiftOutputPath(path string) string {
	path = filepath.ToSlash(path)
	dir, base := filepath.Split(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return filepath.ToSlash(filepath.Join(dir, memberName(stem)+".bhaus"))
}

func swiftModule(path string) string {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i := 0; i+1 < len(parts); i++ {
		if parts[i] == "Sources" {
			return parts[i+1]
		}
	}
	return ""
}

func buildSwiftWorld(files []*swiftSource) *swiftWorld {
	world := &swiftWorld{
		declared: make(map[string]*swiftDecl), protocols: make(map[string]bool),
		modules: make(map[string]bool), externOwner: make(map[string]string),
	}
	for _, file := range files {
		if file.module != "" {
			world.modules[file.module] = true
		}
		for _, decl := range file.decls {
			world.declared[decl.name] = decl
			if decl.kind == "protocol" {
				world.protocols[decl.name] = true
			}
		}
	}
	world.multipleModule = len(world.modules) > 1
	return world
}

func attachSwiftExtensions(files []*swiftSource, world *swiftWorld) {
	for _, file := range files {
		for _, ext := range file.extensions {
			name := swiftBaseTypeName(ext.name)
			decl := world.declared[name]
			if decl == nil {
				continue
			}
			decl.inherits = appendUniqueStrings(decl.inherits, ext.inherits...)
			decl.properties = append(decl.properties, ext.properties...)
			decl.methods = append(decl.methods, ext.methods...)
			decl.staticFuncs = append(decl.staticFuncs, ext.staticFuncs...)
		}
	}
}

func collectSwiftDesignTypes(design *swiftDesign, world *swiftWorld) {
	for _, decl := range design.decls {
		if decl.kind == "enum" || decl.kind == "typealias" {
			continue
		}
		for _, inherited := range keptSwiftInheritances(decl, world) {
			collectSwiftType(inherited, decl.name+"Inheritance", design, world)
		}
		for _, property := range decl.properties {
			collectSwiftType(property.typeSource, decl.name+exportedName(property.name), design, world)
		}
		for _, method := range append(append([]swiftCallable(nil), decl.methods...), decl.staticFuncs...) {
			collectSwiftCallableTypes(method, decl.name+exportedName(method.name), design, world)
		}
	}
	for _, function := range design.functions {
		collectSwiftCallableTypes(function, exportedName(function.name), design, world)
	}
}

func collectSwiftCallableTypes(call swiftCallable, hint string, design *swiftDesign, world *swiftWorld) {
	for i, param := range call.params {
		collectSwiftType(param.typeSource, fmt.Sprintf("%sArgument%d", hint, i+1), design, world)
	}
	if call.resultSource != "" {
		collectSwiftType(call.resultSource, hint+"Result", design, world)
	}
}

func collectSwiftType(source, hint string, design *swiftDesign, world *swiftWorld) {
	_, refs := renderSwiftType(source, hint, world)
	for _, ref := range refs {
		if decl := world.declared[swiftBaseTypeName(ref.name)]; decl != nil {
			if decl.outputPath != design.source.outputPath {
				design.includes[relativeSwiftInclude(design.source.outputPath, decl.outputPath)] = true
			}
			continue
		}
		design.usedExternal[ref.name] = ref.comment
	}
}

type swiftTypeRef struct {
	name    string
	comment string
}

func assignSwiftExternOwners(designs []*swiftDesign, world *swiftWorld) {
	for _, design := range designs {
		for name := range design.usedExternal {
			owner, exists := world.externOwner[name]
			if !exists || design.source.outputPath < owner {
				world.externOwner[name] = design.source.outputPath
			}
		}
		for _, decl := range design.decls {
			if decl.kind == "enum" || decl.kind == "typealias" {
				world.externOwner[swiftDeclName(decl, world)] = design.source.outputPath
			}
		}
	}
	for _, design := range designs {
		for name, comment := range design.usedExternal {
			owner := world.externOwner[name]
			if owner == design.source.outputPath {
				design.externs[name] = comment
			} else if owner != "" {
				design.includes[relativeSwiftInclude(design.source.outputPath, owner)] = true
			}
		}
	}
}

func relativeSwiftInclude(from, to string) string {
	rel, err := filepath.Rel(filepath.Dir(filepath.FromSlash(from)), filepath.FromSlash(to))
	if err != nil {
		return to
	}
	return filepath.ToSlash(rel)
}

func renderSwiftDesign(design *swiftDesign, world *swiftWorld) string {
	var b strings.Builder
	b.WriteString("VERSION " + syntax.CurrentVersion + "\n")

	includes := sortedKeys(design.includes)
	for _, include := range includes {
		if include != design.source.outputPath && include != filepath.Base(design.source.outputPath) {
			fmt.Fprintf(&b, "INCLUDE %s\n", include)
		}
	}

	for _, decl := range design.decls {
		if decl.kind != "enum" && decl.kind != "typealias" {
			continue
		}
		name := swiftDeclName(decl, world)
		if decl.kind == "enum" && len(decl.enumCases) > 0 && len(decl.inherits) == 0 && len(decl.methods) == 0 && len(decl.staticFuncs) == 0 && !strings.Contains(strings.Join(decl.enumCases, ""), "(") {
			renderComments(&b, "", decl.comments)
			renderImportedEnum(&b, name, decl.enumCases)
			continue
		}
		comment := fmt.Sprintf("Swift %s %s has no direct BHaus representation.", decl.kind, decl.name)
		if decl.kind == "enum" && len(decl.enumCases) > 0 {
			comment = fmt.Sprintf("Swift enum %s has cases: %s.", decl.name, strings.Join(decl.enumCases, ", "))
		}
		fmt.Fprintf(&b, "\n# %s\nEXTERN %s\n", comment, name)
	}
	for _, name := range sortedKeys(design.externs) {
		if world.declared[swiftBaseTypeName(name)] != nil {
			continue
		}
		fmt.Fprintf(&b, "\n# %s\nEXTERN %s\n", design.externs[name], name)
	}

	for _, decl := range design.decls {
		if decl.kind == "enum" || decl.kind == "typealias" {
			continue
		}
		b.WriteString("\n")
		renderComments(&b, "", decl.comments)
		kind := "CLASS"
		if decl.kind == "protocol" {
			kind = "PROTOCOL"
		} else if decl.kind == "struct" && len(keptSwiftInheritances(decl, world)) == 0 {
			kind = "STRUCT"
		}
		fmt.Fprintf(&b, "%s %s", kind, swiftDeclName(decl, world))
		if kind == "CLASS" {
			extends, implements := swiftInheritanceKinds(decl, world)
			if extends != "" {
				fmt.Fprintf(&b, " EXTENDS %s", renderSwiftNamedReference(extends, world))
			}
			if len(implements) > 0 {
				rendered := make([]string, 0, len(implements))
				for _, item := range implements {
					rendered = append(rendered, renderSwiftNamedReference(item, world))
				}
				fmt.Fprintf(&b, " IMPLEMENTS %s", strings.Join(rendered, ", "))
			}
		}
		b.WriteString(":\n")
		methods := methodNames(decl.methods)
		for _, property := range decl.properties {
			if methods[property.name] {
				continue
			}
			renderComments(&b, "    ", property.comments)
			typeName, _ := renderSwiftType(property.typeSource, decl.name+exportedName(property.name), world)
			fmt.Fprintf(&b, "    %s %s: %s\n", property.access, memberName(property.name), typeName)
		}
		for _, method := range decl.methods {
			renderSwiftMethod(&b, method, decl.name, world)
		}
	}

	for _, decl := range design.decls {
		for _, function := range decl.staticFuncs {
			renderSwiftFunction(&b, function, swiftDeclName(decl, world), world)
		}
	}
	for _, function := range design.functions {
		renderSwiftFunction(&b, function, swiftFunctionPrefix(design.source.module, world), world)
	}
	return b.String()
}

func renderSwiftMethod(b *strings.Builder, method swiftCallable, owner string, world *swiftWorld) {
	renderComments(b, "    ", method.comments)
	result := renderSwiftResult(method, owner+exportedName(method.name), world)
	override := ""
	if method.isOverride {
		override = "OVERRIDE "
	}
	fmt.Fprintf(b, "    %s%s %s(%s)%s\n", override, method.access, memberName(method.name), renderSwiftParameters(method.params, owner+exportedName(method.name), world), resultSuffix(result))
	for _, intent := range method.intents {
		fmt.Fprintf(b, "        > %s\n", intent)
	}
}

func renderSwiftFunction(b *strings.Builder, function swiftCallable, prefix string, world *swiftWorld) {
	b.WriteString("\n")
	renderComments(b, "", function.comments)
	name := memberName(function.name)
	if prefix != "" {
		name = prefix + "/" + name
	}
	result := renderSwiftResult(function, exportedName(function.name), world)
	fmt.Fprintf(b, "FUNCTION %s(%s)%s\n", name, renderSwiftParameters(function.params, exportedName(function.name), world), resultSuffix(result))
	for _, intent := range function.intents {
		fmt.Fprintf(b, "    > %s\n", intent)
	}
}

func renderSwiftParameters(params []swiftParameter, hint string, world *swiftWorld) string {
	out := make([]string, 0, len(params))
	for i, param := range params {
		typeName, _ := renderSwiftType(param.typeSource, fmt.Sprintf("%sArgument%d", hint, i+1), world)
		if param.label == "" || param.label == "_" {
			out = append(out, typeName)
		} else {
			out = append(out, memberName(param.label)+": "+typeName)
		}
	}
	return strings.Join(out, ", ")
}

func renderSwiftResult(call swiftCallable, hint string, world *swiftWorld) string {
	if strings.TrimSpace(call.resultSource) == "" {
		if call.throws {
			return "Boolean"
		}
		return ""
	}
	result, _ := renderSwiftType(call.resultSource, hint+"Result", world)
	if result == "Swift/Void" {
		result = ""
	}
	if call.throws {
		if result == "" {
			return "Boolean"
		}
		if result != "Boolean" && !strings.HasPrefix(result, "?") {
			return "?" + result
		}
	}
	return result
}

func swiftDeclName(decl *swiftDecl, world *swiftWorld) string {
	if world.multipleModule && decl.module != "" {
		return exportedName(decl.module) + "/" + exportedName(decl.name)
	}
	return exportedName(decl.name)
}

func swiftFunctionPrefix(module string, world *swiftWorld) string {
	if world.multipleModule && module != "" {
		return exportedName(module)
	}
	return ""
}

func renderSwiftNamedReference(source string, world *swiftWorld) string {
	name := swiftBaseTypeName(source)
	if decl := world.declared[name]; decl != nil {
		return swiftDeclName(decl, world)
	}
	return swiftExternalName(source)
}

func methodNames(methods []swiftCallable) map[string]bool {
	out := make(map[string]bool, len(methods))
	for _, method := range methods {
		out[method.name] = true
	}
	return out
}

func keptSwiftInheritances(decl *swiftDecl, world *swiftWorld) []string {
	var kept []string
	for _, inherited := range decl.inherits {
		name := swiftBaseTypeName(inherited)
		if name == "" || isSwiftFrameworkProtocol(name) {
			continue
		}
		kept = appendUniqueStrings(kept, inherited)
	}
	return kept
}

func swiftInheritanceKinds(decl *swiftDecl, world *swiftWorld) (string, []string) {
	kept := keptSwiftInheritances(decl, world)
	if decl.kind != "class" || len(kept) == 0 {
		return "", kept
	}
	first := swiftBaseTypeName(kept[0])
	if world.protocols[first] || looksLikeSwiftProtocol(first) {
		return "", kept
	}
	return kept[0], kept[1:]
}

func looksLikeSwiftProtocol(name string) bool {
	return strings.HasSuffix(name, "Protocol") || strings.HasSuffix(name, "Delegate") || strings.HasSuffix(name, "DataSource") ||
		strings.HasSuffix(name, "able") || strings.HasSuffix(name, "ible") || strings.HasSuffix(name, "ing")
}

var swiftFrameworkProtocols = map[string]bool{
	"View": true, "App": true, "Scene": true, "Commands": true, "ToolbarContent": true,
	"ViewModifier": true, "Shape": true, "InsettableShape": true, "DynamicProperty": true,
	"ButtonStyle": true, "PrimitiveButtonStyle": true, "LabelStyle": true, "ToggleStyle": true,
	"ProgressViewStyle": true, "GaugeStyle": true, "PreviewProvider": true,
	"Codable": true, "Decodable": true, "Encodable": true, "Identifiable": true,
	"Sendable": true, "Hashable": true, "Equatable": true, "Comparable": true,
	"CaseIterable": true, "RawRepresentable": true, "ObservableObject": true,
	"Sequence": true, "Collection": true, "MutableCollection": true, "RandomAccessCollection": true,
	"IteratorProtocol": true, "AsyncSequence": true, "AsyncIteratorProtocol": true, "OptionSet": true,
	"Transferable": true, "ReferenceConvertible": true,
	"Error": true, "LocalizedError": true, "CustomStringConvertible": true,
	"NSApplicationDelegate": true, "UIApplicationDelegate": true, "NSObjectProtocol": true, "NSCopying": true,
}

func isSwiftFrameworkProtocol(name string) bool { return swiftFrameworkProtocols[name] }

func appendUniqueStrings(values []string, additions ...string) []string {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		seen[value] = true
	}
	for _, value := range additions {
		if value = strings.TrimSpace(value); value != "" && !seen[value] {
			seen[value] = true
			values = append(values, value)
		}
	}
	return values
}

func sortedKeys[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// --- Swift type conversion -------------------------------------------------

func renderSwiftType(source, hint string, world *swiftWorld) (string, []swiftTypeRef) {
	source = normalizeSwiftTypeSource(source)
	if source == "" {
		name := exportedName(hint)
		return name, []swiftTypeRef{{name: name, comment: fmt.Sprintf("%s represents a Swift type inferred from source code.", name)}}
	}
	optional := false
	for strings.HasSuffix(source, "?") || strings.HasSuffix(source, "!") {
		optional = true
		source = strings.TrimSpace(source[:len(source)-1])
	}
	source = strings.TrimPrefix(source, "some ")
	source = strings.TrimPrefix(source, "any ")
	source = strings.TrimPrefix(source, "inout ")

	if inner, ok := enclosedSwiftType(source, "[", "]"); ok {
		if colon := topLevelSwiftIndex(inner, ":"); colon >= 0 {
			name := exportedName(hint) + "MapEntry"
			return optionalSwiftType("Array["+name+"]", optional), []swiftTypeRef{{
				name: name, comment: fmt.Sprintf("%s represents entries of a Swift dictionary, which BHaus does not model directly.", name),
			}}
		}
		item, refs := renderSwiftType(inner, hint+"Item", world)
		return optionalSwiftType("Array["+item+"]", optional), refs
	}
	if base, args, ok := splitSwiftGeneric(source); ok {
		switch swiftBaseTypeName(base) {
		case "Array", "ContiguousArray", "Set":
			item, refs := renderSwiftType(firstSwiftTypeArg(args), hint+"Item", world)
			return optionalSwiftType("Array["+item+"]", optional), refs
		case "Optional":
			item, refs := renderSwiftType(firstSwiftTypeArg(args), hint, world)
			return optionalSwiftType(item, true), refs
		case "Dictionary":
			name := exportedName(hint) + "MapEntry"
			return optionalSwiftType("Array["+name+"]", optional), []swiftTypeRef{{name: name, comment: fmt.Sprintf("%s represents entries of a Swift dictionary, which BHaus does not model directly.", name)}}
		default:
			// BHaus has no generics. Keep a known concrete declaration's base
			// identity and extern an unbound external generic.
			source = base
		}
	}
	if strings.HasPrefix(source, "(") && strings.HasSuffix(source, ")") {
		inner := strings.TrimSpace(source[1 : len(source)-1])
		if inner == "" {
			return optionalSwiftType("Swift/Void", optional), nil
		}
		name := exportedName(hint) + "Tuple"
		return optionalSwiftType(name, optional), []swiftTypeRef{{name: name, comment: fmt.Sprintf("%s represents a Swift tuple, which BHaus does not model directly.", name)}}
	}
	if topLevelSwiftIndex(source, "->") >= 0 || strings.HasPrefix(source, "@") {
		name := exportedName(hint) + "Closure"
		return optionalSwiftType(name, optional), []swiftTypeRef{{name: name, comment: fmt.Sprintf("%s represents a Swift closure type.", name)}}
	}
	if topLevelSwiftIndex(source, "&") >= 0 {
		name := exportedName(hint) + "Composition"
		return optionalSwiftType(name, optional), []swiftTypeRef{{name: name, comment: fmt.Sprintf("%s represents the Swift protocol composition %s.", name, source)}}
	}

	base := swiftBaseTypeName(source)
	switch base {
	case "String", "Substring", "StaticString":
		return optionalSwiftType("String", optional), nil
	case "Bool":
		return optionalSwiftType("Boolean", optional), nil
	case "Int", "Int8", "Int16", "Int32", "Int64":
		return optionalSwiftType("Integer", optional), nil
	case "UInt", "UInt8", "UInt16", "UInt32", "UInt64":
		return optionalSwiftType("UnsignedInteger", optional), nil
	case "Float", "Double", "CGFloat", "Decimal":
		return optionalSwiftType("Float", optional), nil
	case "Character", "UnicodeScalar":
		return optionalSwiftType("Character", optional), nil
	case "Void", "Never":
		return optionalSwiftType("Swift/Void", optional), nil
	}
	if decl := world.declared[base]; decl != nil {
		return optionalSwiftType(swiftDeclName(decl, world), optional), []swiftTypeRef{{name: swiftDeclName(decl, world)}}
	}
	name := swiftExternalName(source)
	comment := fmt.Sprintf("Swift type %s is defined outside this design.", source)
	if isKnownAppleType(base) {
		comment = fmt.Sprintf("Apple framework type %s is defined outside this design.", source)
	}
	return optionalSwiftType(name, optional), []swiftTypeRef{{name: name, comment: comment}}
}

func normalizeSwiftTypeSource(source string) string {
	source = strings.TrimSpace(source)
	source = strings.TrimPrefix(source, "borrowing ")
	source = strings.TrimPrefix(source, "consuming ")
	return strings.Join(strings.Fields(source), " ")
}

func optionalSwiftType(name string, optional bool) string {
	if optional && !strings.HasPrefix(name, "?") {
		return "?" + name
	}
	return name
}

func enclosedSwiftType(source, open, close string) (string, bool) {
	if strings.HasPrefix(source, open) && strings.HasSuffix(source, close) {
		return strings.TrimSpace(source[len(open) : len(source)-len(close)]), true
	}
	return "", false
}

func splitSwiftGeneric(source string) (string, string, bool) {
	open := topLevelSwiftIndex(source, "<")
	if open < 1 || !strings.HasSuffix(source, ">") {
		return "", "", false
	}
	return strings.TrimSpace(source[:open]), strings.TrimSpace(source[open+1 : len(source)-1]), true
}

func firstSwiftTypeArg(args string) string {
	if comma := topLevelSwiftIndex(args, ","); comma >= 0 {
		return strings.TrimSpace(args[:comma])
	}
	return strings.TrimSpace(args)
}

func topLevelSwiftIndex(source, target string) int {
	depth := 0
	for i := 0; i < len(source); i++ {
		if depth == 0 && strings.HasPrefix(source[i:], target) {
			return i
		}
		switch source[i] {
		case '(', '[', '<':
			depth++
		case ')', ']', '>':
			if target == ">" && depth == 0 {
				return i
			}
			depth--
		}
	}
	return -1
}

func swiftBaseTypeName(source string) string {
	source = normalizeSwiftTypeSource(source)
	source = strings.Trim(source, "?! ")
	source = strings.TrimPrefix(source, "some ")
	source = strings.TrimPrefix(source, "any ")
	if generic := strings.Index(source, "<"); generic >= 0 {
		source = source[:generic]
	}
	if dot := strings.LastIndex(source, "."); dot >= 0 {
		source = source[dot+1:]
	}
	if slash := strings.LastIndex(source, "/"); slash >= 0 {
		source = source[slash+1:]
	}
	return strings.TrimSpace(source)
}

func swiftExternalName(source string) string {
	source = strings.TrimSpace(strings.Trim(source, "?!"))
	if generic := strings.Index(source, "<"); generic >= 0 {
		source = source[:generic]
	}
	parts := strings.Split(source, ".")
	for i, part := range parts {
		parts[i] = exportedName(strings.TrimSpace(part))
	}
	return strings.Join(parts, "/")
}

var appleTypes = map[string]bool{
	"UUID": true, "Date": true, "URL": true, "Data": true, "Locale": true, "TimeZone": true,
	"View": true, "Color": true, "Image": true, "Text": true, "Binding": true, "Environment": true, "LocalizedStringKey": true,
	"AnyView": true, "Animation": true, "Transaction": true, "Namespace": true, "NavigationPath": true,
	"Angle": true, "UnitPoint": true, "EdgeInsets": true, "Font": true, "Gradient": true, "Path": true,
	"GeometryProxy": true, "AnyTransition": true, "Axis": true, "Alignment": true,
	"Published": true, "StateObject": true, "ObservedObject": true, "EnvironmentObject": true,
	"NSError": true, "NSObject": true, "UIView": true, "UIViewController": true, "NSView": true, "NSViewController": true,
}

func isKnownAppleType(name string) bool { return appleTypes[name] }

// --- Parser ----------------------------------------------------------------

type swiftParser struct {
	tokens []swiftToken
	pos    int
}

func (p *swiftParser) parseFile() ([]*swiftDecl, []swiftCallable, []swiftExtension) {
	var decls []*swiftDecl
	var functions []swiftCallable
	var extensions []swiftExtension
	var comments []string
	for p.pos < len(p.tokens) {
		if p.tokens[p.pos].kind == swiftComment {
			comments = append(comments, swiftCommentLines(p.tokens[p.pos].text)...)
			p.pos++
			continue
		}
		start := p.pos
		access, isStatic, isOverride := p.consumeSwiftPrefix()
		if p.pos >= len(p.tokens) {
			break
		}
		switch p.tokens[p.pos].text {
		case "struct", "class", "actor", "protocol", "enum", "typealias":
			if decl := p.parseTypeDecl(access, comments); decl != nil {
				decl.source = swiftFingerprint(p.tokens[start:p.pos], comments)
				decls = append(decls, decl)
			}
			comments = nil
		case "extension":
			if ext := p.parseExtension(access); ext != nil {
				ext.source = swiftFingerprint(p.tokens[start:p.pos], nil)
				extensions = append(extensions, *ext)
			}
			comments = nil
		case "func":
			if function, ok := p.parseCallable(access, isStatic, isOverride, comments); ok && access != "PRIVATE" {
				function.source = swiftFingerprint(p.tokens[start:p.pos], comments)
				functions = append(functions, function)
			}
			comments = nil
		case "import":
			p.skipSwiftImport()
			comments = nil
		default:
			if p.tokens[start].text == "{" {
				if close := matchingSwiftToken(p.tokens, start, "{", "}"); close >= start {
					p.pos = close + 1
				} else {
					p.pos = start + 1
				}
			} else {
				p.pos = start + 1
			}
			if p.tokens[start].kind != swiftComment {
				comments = nil
			}
		}
	}
	return decls, functions, extensions
}

var swiftModifiers = map[string]bool{
	"public": true, "open": true, "internal": true, "private": true, "fileprivate": true,
	"final": true, "indirect": true, "nonisolated": true, "isolated": true, "distributed": true,
	"static": true, "mutating": true, "nonmutating": true, "override": true,
	"required": true, "convenience": true, "lazy": true, "weak": true, "unowned": true,
	"package": true, "prefix": true, "postfix": true, "infix": true,
}

func (p *swiftParser) consumeSwiftPrefix() (string, bool, bool) {
	access := "PUBLIC"
	isStatic := false
	isOverride := false
	for p.pos < len(p.tokens) {
		if p.tokens[p.pos].text == "@" {
			p.skipSwiftAttribute()
			continue
		}
		modifier := p.tokens[p.pos].text
		if !swiftModifiers[modifier] {
			break
		}
		setterRestriction := (modifier == "private" || modifier == "fileprivate") && p.pos+1 < len(p.tokens) && p.tokens[p.pos+1].text == "("
		switch modifier {
		case "private", "fileprivate":
			if !setterRestriction {
				access = "PRIVATE"
			}
		case "static", "class":
			isStatic = true
		case "override":
			isOverride = true
		}
		p.pos++
		if (modifier == "private" || modifier == "fileprivate" || modifier == "internal" || modifier == "public") && p.peek("(") {
			if close := matchingSwiftToken(p.tokens, p.pos, "(", ")"); close >= p.pos {
				p.pos = close + 1
			}
		}
	}
	return access, isStatic, isOverride
}

func (p *swiftParser) skipSwiftAttribute() {
	p.pos++
	if p.pos < len(p.tokens) {
		p.pos++
	}
	if p.pos < len(p.tokens) && p.tokens[p.pos].text == "(" {
		p.pos = matchingSwiftToken(p.tokens, p.pos, "(", ")") + 1
	}
}

func (p *swiftParser) parseTypeDecl(access string, comments []string) *swiftDecl {
	kind := p.tokens[p.pos].text
	p.pos++
	if p.pos >= len(p.tokens) || p.tokens[p.pos].kind != swiftIdentifier {
		return nil
	}
	name := p.tokens[p.pos].text
	p.pos++
	decl := &swiftDecl{kind: kind, name: name, access: access, comments: ordinarySwiftComments(comments), sourceStruct: kind == "struct"}
	if kind == "actor" {
		decl.kind = "class"
	}
	if kind == "typealias" {
		p.skipToDeclarationBoundary()
		return decl
	}
	p.skipSwiftGenericClause()
	if p.consume(":") {
		start := p.pos
		end := p.findTopLevelToken("{", "where")
		if end < 0 {
			return decl
		}
		decl.inherits = swiftCommaSeparatedSources(p.tokens[start:end])
		p.pos = end
		if p.peek("where") {
			p.skipUntil("{")
		}
	}
	if !p.peek("{") {
		p.skipUntil("{")
	}
	if !p.peek("{") {
		return decl
	}
	open := p.pos
	close := matchingSwiftToken(p.tokens, open, "{", "}")
	if close < open {
		p.pos++
		return decl
	}
	if decl.kind == "enum" {
		decl.enumCases = parseSwiftEnumCases(p.tokens[open+1 : close])
	} else {
		members := swiftParser{tokens: p.tokens[open+1 : close]}
		decl.properties, decl.methods, decl.staticFuncs = members.parseMembers(decl.kind == "protocol")
	}
	p.pos = close + 1
	return decl
}

func (p *swiftParser) parseExtension(access string) *swiftExtension {
	p.pos++
	start := p.pos
	end := p.findTopLevelToken(":", "{", "where")
	if end < 0 {
		return nil
	}
	ext := &swiftExtension{name: swiftTokensSource(p.tokens[start:end])}
	p.pos = end
	if p.consume(":") {
		start = p.pos
		end = p.findTopLevelToken("{", "where")
		if end < 0 {
			return ext
		}
		ext.inherits = swiftCommaSeparatedSources(p.tokens[start:end])
		p.pos = end
	}
	if p.peek("where") {
		for p.pos < len(p.tokens) && !p.peek("{") {
			if p.tokens[p.pos].newlineBefore && isLikelySwiftMemberStart(p.tokens, p.pos) {
				break
			}
			p.pos++
		}
	}
	if !p.peek("{") {
		p.skipUntil("{")
	}
	if !p.peek("{") {
		return ext
	}
	close := matchingSwiftToken(p.tokens, p.pos, "{", "}")
	if close < p.pos {
		return ext
	}
	members := swiftParser{tokens: p.tokens[p.pos+1 : close]}
	ext.properties, ext.methods, ext.staticFuncs = members.parseMembers(false)
	if access == "PRIVATE" {
		for i := range ext.properties {
			if ext.properties[i].access == "PUBLIC" {
				ext.properties[i].access = "PRIVATE"
			}
		}
		for i := range ext.methods {
			if ext.methods[i].access == "PUBLIC" {
				ext.methods[i].access = "PRIVATE"
			}
		}
		for i := range ext.staticFuncs {
			if ext.staticFuncs[i].access == "PUBLIC" {
				ext.staticFuncs[i].access = "PRIVATE"
			}
		}
		ext.staticFuncs = nil // BHaus top-level functions have no private visibility.
	}
	p.pos = close + 1
	return ext
}

func (p *swiftParser) parseMembers(protocol bool) ([]swiftProperty, []swiftCallable, []swiftCallable) {
	var properties []swiftProperty
	var methods, staticFuncs []swiftCallable
	var comments []string
	for p.pos < len(p.tokens) {
		if p.tokens[p.pos].kind == swiftComment {
			comments = append(comments, swiftCommentLines(p.tokens[p.pos].text)...)
			p.pos++
			continue
		}
		start := p.pos
		access, isStatic, isOverride := p.consumeSwiftPrefix()
		if p.pos < len(p.tokens) && p.tokens[p.pos].text == "class" && p.pos+1 < len(p.tokens) && (p.tokens[p.pos+1].text == "func" || p.tokens[p.pos+1].text == "var") {
			p.pos++
			isStatic = true
		}
		if p.pos >= len(p.tokens) {
			break
		}
		switch p.tokens[p.pos].text {
		case "let", "var":
			if property, ok := p.parseProperty(access, comments, protocol); ok && !isStatic {
				properties = append(properties, property)
			}
			comments = nil
		case "func":
			if method, ok := p.parseCallable(access, isStatic, isOverride, comments); ok {
				if isStatic && access != "PRIVATE" {
					staticFuncs = append(staticFuncs, method)
				} else {
					methods = append(methods, method)
				}
			}
			comments = nil
		case "init", "deinit", "subscript", "typealias", "associatedtype":
			p.skipMemberDeclaration()
			comments = nil
		case "struct", "class", "actor", "protocol", "enum":
			p.skipMemberDeclaration()
			comments = nil
		default:
			if p.tokens[start].text == "{" {
				if close := matchingSwiftToken(p.tokens, start, "{", "}"); close >= start {
					p.pos = close + 1
				} else {
					p.pos = start + 1
				}
			} else {
				p.pos = start + 1
			}
			comments = nil
		}
	}
	return properties, methods, staticFuncs
}

func (p *swiftParser) parseProperty(access string, comments []string, protocol bool) (swiftProperty, bool) {
	p.pos++
	if p.pos >= len(p.tokens) || p.tokens[p.pos].kind != swiftIdentifier {
		p.skipMemberDeclaration()
		return swiftProperty{}, false
	}
	name := p.tokens[p.pos].text
	p.pos++
	property := swiftProperty{name: name, access: access, comments: ordinarySwiftComments(comments)}
	if p.consume(":") {
		start := p.pos
		end := p.findPropertyTypeEnd()
		property.typeSource = swiftTokensSource(p.tokens[start:end])
		p.pos = end
	}
	if p.consume("=") {
		start := p.pos
		end := p.findExpressionEnd()
		if property.typeSource == "" {
			property.typeSource = inferSwiftType(p.tokens[start:end])
		}
		p.pos = end
	}
	if p.peek("{") {
		property.computed = true
		close := matchingSwiftToken(p.tokens, p.pos, "{", "}")
		if close >= p.pos {
			p.pos = close + 1
		}
	}
	if property.typeSource == "" {
		property.typeSource = exportedName(name) + "Value"
	}
	_ = protocol
	return property, true
}

func (p *swiftParser) parseCallable(access string, isStatic, isOverride bool, comments []string) (swiftCallable, bool) {
	p.pos++
	if p.pos >= len(p.tokens) || p.tokens[p.pos].kind != swiftIdentifier {
		p.skipMemberDeclaration()
		return swiftCallable{}, false
	}
	name := p.tokens[p.pos].text
	p.pos++
	p.skipSwiftGenericClause()
	if !p.peek("(") {
		p.skipMemberDeclaration()
		return swiftCallable{}, false
	}
	close := matchingSwiftToken(p.tokens, p.pos, "(", ")")
	if close < p.pos {
		return swiftCallable{}, false
	}
	params := parseSwiftParameters(p.tokens[p.pos+1 : close])
	p.pos = close + 1
	call := swiftCallable{name: name, access: access, params: params, isStatic: isStatic, isOverride: isOverride}
	for p.pos < len(p.tokens) && (p.peek("async") || p.peek("reasync") || p.peek("throws") || p.peek("rethrows")) {
		if p.peek("throws") || p.peek("rethrows") {
			call.throws = true
		}
		p.pos++
		if p.peek("(") { // typed throws
			p.pos = matchingSwiftToken(p.tokens, p.pos, "(", ")") + 1
		}
	}
	if p.consume("->") {
		start := p.pos
		end := p.findSwiftSignatureEnd()
		if end < 0 {
			end = len(p.tokens)
		}
		call.resultSource = swiftTokensSource(p.tokens[start:end])
		p.pos = end
	}
	if p.peek("where") {
		for p.pos < len(p.tokens) && !p.peek("{") {
			if p.tokens[p.pos].newlineBefore && isLikelySwiftMemberStart(p.tokens, p.pos) {
				break
			}
			p.pos++
		}
	}
	bodyComments := []string(nil)
	if p.peek("{") {
		close = matchingSwiftToken(p.tokens, p.pos, "{", "}")
		if close >= p.pos {
			for _, token := range p.tokens[p.pos+1 : close] {
				if token.kind == swiftComment {
					bodyComments = append(bodyComments, swiftCommentLines(token.text)...)
				}
			}
			p.pos = close + 1
		}
	}
	documentation := swiftDocumentation(comments, bodyComments, name, call.resultSource != "" || call.throws)
	call.comments = documentation.comments
	call.intents = documentation.intents
	return call, true
}

func (p *swiftParser) findSwiftSignatureEnd() int {
	depth := 0
	for i := p.pos; i < len(p.tokens); i++ {
		text := p.tokens[i].text
		if depth == 0 && (text == "{" || text == "where" || text == ";" || (i > p.pos && p.tokens[i].newlineBefore)) {
			return i
		}
		switch text {
		case "(", "[", "<":
			depth++
		case ")", "]", ">":
			depth--
		}
	}
	return -1
}

func parseSwiftParameters(tokens []swiftToken) []swiftParameter {
	var params []swiftParameter
	for _, part := range splitSwiftTokens(tokens, ",") {
		part = trimSwiftTokens(part)
		for len(part) > 0 && (part[0].text == "@" || swiftParameterModifier(part[0].text)) {
			if part[0].text == "@" {
				end := 2
				if end < len(part) && part[end].text == "(" {
					end = matchingSwiftToken(part, end, "(", ")") + 1
				}
				part = part[min(end, len(part)):]
			} else {
				part = part[1:]
			}
		}
		colon := topLevelSwiftToken(part, ":")
		if colon < 0 {
			continue
		}
		names := identifierTexts(part[:colon])
		label := ""
		if len(names) > 0 {
			label = names[0]
		}
		typeTokens := part[colon+1:]
		if equal := topLevelSwiftToken(typeTokens, "="); equal >= 0 {
			typeTokens = typeTokens[:equal]
		}
		variadic := false
		if len(typeTokens) > 0 && typeTokens[len(typeTokens)-1].text == "..." {
			variadic = true
			typeTokens = typeTokens[:len(typeTokens)-1]
		}
		typeSource := swiftTokensSource(typeTokens)
		if variadic {
			typeSource = "[" + typeSource + "]"
		}
		params = append(params, swiftParameter{label: label, typeSource: typeSource})
	}
	return params
}

func swiftParameterModifier(value string) bool {
	return value == "inout" || value == "borrowing" || value == "consuming" || value == "isolated" || value == "sending"
}

func parseSwiftEnumCases(tokens []swiftToken) []string {
	var cases []string
	depth := 0
	for i := 0; i < len(tokens); i++ {
		switch tokens[i].text {
		case "{", "(", "[", "<":
			depth++
		case "}", ")", "]", ">":
			depth--
		}
		if depth != 0 || tokens[i].text != "case" {
			continue
		}
		for i++; i < len(tokens); i++ {
			if tokens[i].kind != swiftIdentifier {
				if tokens[i].text == "case" || tokens[i].text == "}" {
					i--
					break
				}
				continue
			}
			name := memberName(tokens[i].text)
			if i+1 < len(tokens) && tokens[i+1].text == "(" {
				close := matchingSwiftToken(tokens, i+1, "(", ")")
				if close > i {
					payload := swiftTokensSource(tokens[i+2 : close])
					name += "(" + payload + ")"
					i = close
				}
			}
			cases = append(cases, name)
			if i+1 >= len(tokens) || tokens[i+1].text != "," {
				break
			}
			i++
		}
	}
	return cases
}

func inferSwiftType(tokens []swiftToken) string {
	tokens = trimSwiftTokens(tokens)
	if len(tokens) == 0 {
		return ""
	}
	if (tokens[0].text == "-" || tokens[0].text == "+") && len(tokens) > 1 {
		return inferSwiftType(tokens[1:])
	}
	if tokens[0].kind == swiftString {
		return "String"
	}
	if tokens[0].kind == swiftNumber {
		if strings.Contains(tokens[0].text, ".") {
			return "Double"
		}
		return "Int"
	}
	switch tokens[0].text {
	case "true", "false":
		return "Bool"
	case "nil":
		return "Any?"
	case "[":
		if len(tokens) > 1 && tokens[1].text == "]" {
			return "[Any]"
		}
		if close := matchingSwiftToken(tokens, 0, "[", "]"); close > 1 {
			if close+1 < len(tokens) && tokens[close+1].text == "(" {
				return "[" + swiftTokensSource(tokens[1:close]) + "]"
			}
			first := splitSwiftTokens(tokens[1:close], ",")[0]
			if colon := topLevelSwiftToken(first, ":"); colon >= 0 {
				return "[" + inferSwiftType(first[:colon]) + ": " + inferSwiftType(first[colon+1:]) + "]"
			}
			return "[" + inferSwiftType(first) + "]"
		}
	}
	if tokens[0].kind == swiftIdentifier && len(tokens) > 1 && (tokens[1].text == "(" || tokens[1].text == ".") {
		return tokens[0].text
	}
	return ""
}

func (p *swiftParser) skipSwiftGenericClause() {
	if p.peek("<") {
		if close := matchingSwiftToken(p.tokens, p.pos, "<", ">"); close >= p.pos {
			p.pos = close + 1
		}
	}
}

func (p *swiftParser) findTopLevelToken(values ...string) int {
	wanted := make(map[string]bool, len(values))
	for _, value := range values {
		wanted[value] = true
	}
	depth := 0
	for i := p.pos; i < len(p.tokens); i++ {
		text := p.tokens[i].text
		if depth == 0 && wanted[text] {
			return i
		}
		switch text {
		case "(", "[", "<":
			depth++
		case ")", "]", ">":
			depth--
		}
	}
	return -1
}

func (p *swiftParser) findPropertyTypeEnd() int {
	depth := 0
	for i := p.pos; i < len(p.tokens); i++ {
		text := p.tokens[i].text
		if depth == 0 && (text == "=" || text == "{" || text == ";" || p.tokens[i].kind == swiftComment || (i > p.pos && p.tokens[i].newlineBefore)) {
			return i
		}
		switch text {
		case "(", "[", "<":
			depth++
		case ")", "]", ">":
			depth--
		}
	}
	return len(p.tokens)
}

func (p *swiftParser) findExpressionEnd() int {
	depth := 0
	for i := p.pos; i < len(p.tokens); i++ {
		text := p.tokens[i].text
		if depth == 0 && (text == ";" || p.tokens[i].kind == swiftComment || isLikelySwiftMemberStart(p.tokens, i) || (i > p.pos && p.tokens[i].newlineBefore && !swiftExpressionContinues(p.tokens[i-1].text))) {
			return i
		}
		switch text {
		case "(", "[", "{", "<":
			depth++
		case ")", "]", "}", ">":
			depth--
		}
	}
	return len(p.tokens)
}

func swiftExpressionContinues(previous string) bool {
	switch previous {
	case "=", ".", ",", "(", "[", "{", "<", "->", "&&", "||", "??", "+", "-", "*", "/":
		return true
	}
	return false
}

func isLikelySwiftMemberStart(tokens []swiftToken, index int) bool {
	if index < 0 || index >= len(tokens) {
		return false
	}
	text := tokens[index].text
	switch text {
	case "let", "var", "func", "init", "deinit", "subscript", "typealias", "struct", "class", "enum", "protocol":
		return true
	}
	if swiftModifiers[text] {
		for i := index + 1; i < len(tokens) && i <= index+4; i++ {
			if !swiftModifiers[tokens[i].text] {
				switch tokens[i].text {
				case "let", "var", "func", "init", "subscript", "typealias", "struct", "class", "enum", "protocol":
					return true
				}
				return false
			}
		}
	}
	return false
}

func (p *swiftParser) skipMemberDeclaration() {
	start := p.pos
	for p.pos < len(p.tokens) {
		if p.pos > start && p.tokens[p.pos].newlineBefore {
			return
		}
		if p.peek("{") {
			close := matchingSwiftToken(p.tokens, p.pos, "{", "}")
			if close >= p.pos {
				p.pos = close + 1
			}
			return
		}
		if p.peek(";") {
			p.pos++
			return
		}
		p.pos++
	}
}

func (p *swiftParser) skipToDeclarationBoundary() {
	start := p.pos
	for p.pos < len(p.tokens) && !p.peek(";") && (p.pos == start || !p.tokens[p.pos].newlineBefore) {
		p.pos++
	}
	if p.peek(";") {
		p.pos++
	}
}

func (p *swiftParser) skipSwiftImport() {
	// import [kind] Module[.Declaration]. Swift imports are line-oriented and
	// do not normally carry semicolons.
	p.pos++
	for p.pos < len(p.tokens) && !p.tokens[p.pos].newlineBefore && !p.peek(";") {
		p.pos++
	}
	if p.peek(";") {
		p.pos++
	}
}

func (p *swiftParser) skipUntil(value string) {
	for p.pos < len(p.tokens) && !p.peek(value) {
		p.pos++
	}
}

func (p *swiftParser) consume(value string) bool {
	if !p.peek(value) {
		return false
	}
	p.pos++
	return true
}

func (p *swiftParser) peek(value string) bool {
	return p.pos < len(p.tokens) && p.tokens[p.pos].text == value
}

// --- Lexer and token helpers ----------------------------------------------

func lexSwift(source string) ([]swiftToken, error) {
	var tokens []swiftToken
	newlineBefore := false
	emit := func(token swiftToken) {
		token.newlineBefore = newlineBefore
		tokens = append(tokens, token)
		newlineBefore = false
	}
	for i := 0; i < len(source); {
		r, size := utf8.DecodeRuneInString(source[i:])
		if unicode.IsSpace(r) {
			if r == '\n' || r == '\r' {
				newlineBefore = true
			}
			i += size
			continue
		}
		start := i
		if strings.HasPrefix(source[i:], "//") {
			i += 2
			for i < len(source) && source[i] != '\n' {
				i++
			}
			emit(swiftToken{kind: swiftComment, text: source[start:i], start: start, end: i})
			continue
		}
		if strings.HasPrefix(source[i:], "/*") {
			depth := 1
			i += 2
			for i < len(source) && depth > 0 {
				switch {
				case strings.HasPrefix(source[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(source[i:], "*/"):
					depth--
					i += 2
				default:
					_, n := utf8.DecodeRuneInString(source[i:])
					i += n
				}
			}
			if depth != 0 {
				return nil, fmt.Errorf("unterminated block comment at byte %d", start)
			}
			emit(swiftToken{kind: swiftComment, text: source[start:i], start: start, end: i})
			if strings.Contains(source[start:i], "\n") {
				newlineBefore = true
			}
			continue
		}
		if isSwiftStringStart(source, i) {
			end, err := scanSwiftString(source, i)
			if err != nil {
				return nil, err
			}
			emit(swiftToken{kind: swiftString, text: source[i:end], start: i, end: end})
			i = end
			continue
		}
		if source[i] == '`' {
			i++
			for i < len(source) && source[i] != '`' {
				i++
			}
			text := source[start+1 : i]
			if i < len(source) {
				i++
			}
			emit(swiftToken{kind: swiftIdentifier, text: text, start: start, end: i})
			continue
		}
		if isSwiftIdentifierStart(r) {
			i += size
			for i < len(source) {
				next, n := utf8.DecodeRuneInString(source[i:])
				if !isSwiftIdentifierContinue(next) {
					break
				}
				i += n
			}
			emit(swiftToken{kind: swiftIdentifier, text: source[start:i], start: start, end: i})
			continue
		}
		if unicode.IsDigit(r) {
			i += size
			for i < len(source) {
				next, n := utf8.DecodeRuneInString(source[i:])
				if !(unicode.IsDigit(next) || unicode.IsLetter(next) || next == '_' || next == '.') {
					break
				}
				i += n
			}
			emit(swiftToken{kind: swiftNumber, text: source[start:i], start: start, end: i})
			continue
		}
		matched := ""
		for _, operator := range []string{"...", "->", "==", "!=", "<=", ">=", "&&", "||", "??", "?.", "..<"} {
			if strings.HasPrefix(source[i:], operator) {
				matched = operator
				break
			}
		}
		if matched == "" {
			matched = source[i : i+size]
		}
		i += len(matched)
		emit(swiftToken{kind: swiftSymbol, text: matched, start: start, end: i})
	}
	return tokens, nil
}

func isSwiftStringStart(source string, start int) bool {
	i := start
	for i < len(source) && source[i] == '#' {
		i++
	}
	return i < len(source) && source[i] == '"'
}

func scanSwiftString(source string, start int) (int, error) {
	i := start
	hashes := 0
	for i < len(source) && source[i] == '#' {
		hashes++
		i++
	}
	if i >= len(source) || source[i] != '"' {
		return start + 1, nil
	}
	multiline := strings.HasPrefix(source[i:], "\"\"\"")
	quoteLen := 1
	if multiline {
		quoteLen = 3
	}
	i += quoteLen
	closing := strings.Repeat("\"", quoteLen) + strings.Repeat("#", hashes)
	for i < len(source) {
		if strings.HasPrefix(source[i:], closing) {
			return i + len(closing), nil
		}
		if source[i] == '\\' && hashes == 0 {
			i++
			if i < len(source) {
				_, n := utf8.DecodeRuneInString(source[i:])
				i += n
			}
			continue
		}
		_, n := utf8.DecodeRuneInString(source[i:])
		i += n
	}
	return 0, fmt.Errorf("unterminated string literal at byte %d", start)
}

func isSwiftIdentifierStart(r rune) bool { return r == '_' || unicode.IsLetter(r) || r >= 0x80 }
func isSwiftIdentifierContinue(r rune) bool {
	return isSwiftIdentifierStart(r) || unicode.IsDigit(r)
}

func matchingSwiftToken(tokens []swiftToken, open int, left, right string) int {
	if open < 0 || open >= len(tokens) || tokens[open].text != left {
		return -1
	}
	depth := 0
	for i := open; i < len(tokens); i++ {
		if tokens[i].text == left {
			depth++
		} else if tokens[i].text == right {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func validateSwiftDelimiters(tokens []swiftToken) error {
	type opening struct {
		text  string
		start int
	}
	var stack []opening
	pairs := map[string]string{")": "(", "]": "[", "}": "{"}
	for _, token := range tokens {
		if token.kind == swiftComment || token.kind == swiftString {
			continue
		}
		switch token.text {
		case "(", "[", "{":
			stack = append(stack, opening{text: token.text, start: token.start})
		case ")", "]", "}":
			if len(stack) == 0 || stack[len(stack)-1].text != pairs[token.text] {
				return fmt.Errorf("unexpected %q at byte %d", token.text, token.start)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		last := stack[len(stack)-1]
		return fmt.Errorf("unclosed %q at byte %d", last.text, last.start)
	}
	return nil
}

func splitSwiftTokens(tokens []swiftToken, separator string) [][]swiftToken {
	var parts [][]swiftToken
	start, depth := 0, 0
	for i, token := range tokens {
		switch token.text {
		case "(", "[", "{", "<":
			depth++
		case ")", "]", "}", ">":
			depth--
		}
		if depth == 0 && token.text == separator {
			parts = append(parts, tokens[start:i])
			start = i + 1
		}
	}
	parts = append(parts, tokens[start:])
	return parts
}

func topLevelSwiftToken(tokens []swiftToken, target string) int {
	depth := 0
	for i, token := range tokens {
		if depth == 0 && token.text == target {
			return i
		}
		switch token.text {
		case "(", "[", "{", "<":
			depth++
		case ")", "]", "}", ">":
			depth--
		}
	}
	return -1
}

func trimSwiftTokens(tokens []swiftToken) []swiftToken {
	for len(tokens) > 0 && (tokens[0].kind == swiftComment || tokens[0].text == ";") {
		tokens = tokens[1:]
	}
	for len(tokens) > 0 && (tokens[len(tokens)-1].kind == swiftComment || tokens[len(tokens)-1].text == ";") {
		tokens = tokens[:len(tokens)-1]
	}
	return tokens
}

func swiftTokensSource(tokens []swiftToken) string {
	var b strings.Builder
	previous := ""
	for _, token := range tokens {
		if token.kind == swiftComment {
			continue
		}
		if b.Len() > 0 && swiftTokensNeedSpace(previous, token.text) {
			b.WriteByte(' ')
		}
		b.WriteString(token.text)
		previous = token.text
	}
	return strings.TrimSpace(b.String())
}

func swiftTokensNeedSpace(previous, current string) bool {
	if previous == "" {
		return false
	}
	noBefore := map[string]bool{")": true, "]": true, ">": true, ",": true, ".": true, "?": true, "!": true, ":": true}
	noAfter := map[string]bool{"(": true, "[": true, "<": true, ".": true, "@": true}
	return !noBefore[current] && !noAfter[previous]
}

func swiftCommaSeparatedSources(tokens []swiftToken) []string {
	var out []string
	for _, part := range splitSwiftTokens(tokens, ",") {
		if source := swiftTokensSource(part); source != "" {
			out = append(out, source)
		}
	}
	return out
}

func identifierTexts(tokens []swiftToken) []string {
	var out []string
	for _, token := range tokens {
		if token.kind == swiftIdentifier && !swiftParameterModifier(token.text) {
			out = append(out, token.text)
		}
	}
	return out
}

// --- Comments and intents --------------------------------------------------

func swiftCommentLines(comment string) []string {
	if strings.HasPrefix(comment, "//") {
		return []string{strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(comment, "///"), "//"))}
	}
	comment = strings.TrimPrefix(comment, "/*")
	comment = strings.TrimPrefix(comment, "*")
	comment = strings.TrimSuffix(comment, "*/")
	var lines []string
	for _, line := range strings.Split(comment, "\n") {
		lines = append(lines, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*")))
	}
	return lines
}

type swiftDoc struct {
	intents  []string
	comments []string
}

func swiftDocumentation(doc, body []string, subject string, returns bool) swiftDoc {
	explicit := append(swiftMarkedIntents(doc), swiftMarkedIntents(body)...)
	var derived, comments []string
	for _, sentence := range sentenceBoundary.Split(strings.Join(swiftOrdinaryLines(doc), " "), -1) {
		if intent := derivedImperativeIntent(sentence, subject, returns); intent != "" {
			derived = append(derived, intent)
		} else if comment := strings.TrimSpace(sentence); comment != "" {
			comments = append(comments, strings.TrimRight(comment, ".!?"))
		}
	}
	combined := make([]string, 0, 3)
	seen := make(map[string]bool)
	for group, values := range [][]string{explicit, derived} {
		for _, value := range values {
			intent := strings.TrimSpace(value)
			if group == 0 {
				intent = imperativeIntent(value, subject, returns)
			}
			key := strings.ToLower(intent)
			if intent != "" && !seen[key] && len(combined) < 3 {
				seen[key] = true
				combined = append(combined, intent)
			}
		}
	}
	return swiftDoc{intents: combined, comments: comments}
}

func ordinarySwiftComments(lines []string) []string { return swiftOrdinaryLines(lines) }

func swiftOrdinaryLines(lines []string) []string {
	var out []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if line == "" || strings.HasPrefix(line, ">") || strings.HasPrefix(lower, "todo:") || strings.HasPrefix(lower, "intent:") {
			continue
		}
		out = append(out, line)
	}
	return out
}

func swiftMarkedIntents(lines []string) []string {
	var intents []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "todo:"):
			intents = append(intents, strings.TrimSpace(line[len("TODO:"):]))
		case strings.HasPrefix(lower, "intent:"):
			intents = append(intents, strings.TrimSpace(line[len("Intent:"):]))
		case strings.HasPrefix(line, ">"):
			intents = append(intents, strings.TrimSpace(strings.TrimPrefix(line, ">")))
		}
	}
	return intents
}
