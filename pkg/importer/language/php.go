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

func init() { importer.Register(phpImporter{}) }

// phpImporter extracts PHP 8 declarations without requiring PHP at runtime.
type phpImporter struct{}

func (phpImporter) Language() string     { return "php" }
func (phpImporter) Extensions() []string { return []string{".php"} }

type phpTokenKind uint8

const (
	phpIdentifier phpTokenKind = iota
	phpVariable
	phpString
	phpNumber
	phpSymbol
	phpComment
)

type phpToken struct {
	start int // Byte offset in the original source.
	kind  phpTokenKind
	text  string
}

type phpSource struct {
	path, outputPath, namespace string
	uses                        map[string]string
	decls                       []*phpDecl
	functions                   []phpCallable
}

type phpDecl struct {
	source                            string
	kind, name, namespace, outputPath string
	comments                          []string
	extends                           string
	implements                        []string
	properties                        []phpProperty
	methods                           []phpCallable
	staticFuncs                       []phpCallable
	enumCases                         []string
	backedEnum                        bool
}

type phpProperty struct {
	name, access, typeSource string
	comments                 []string
}

type phpCallable struct {
	body                       string
	source                     string
	name, access, resultSource string
	params                     []phpParameter
	comments, intents          []string
	isStatic, isOverride       bool
}

type phpParameter struct {
	name, typeSource string
}

type phpWorld struct {
	declared    map[string]*phpDecl
	externOwner map[string]string
}

type phpDesign struct {
	source       *phpSource
	externs      map[string]string
	usedExternal map[string]string
	includes     map[string]bool
}

func (phpImporter) Import(sources []importer.SourceFile) (importer.Result, error) {
	return (phpImporter{}).ImportWithOptions(sources, importer.Options{})
}

func (phpImporter) ImportWithOptions(sources []importer.SourceFile, options importer.Options) (importer.Result, error) {
	return importer.Collect((phpImporter{}).Stream(context.Background(), sources, options))
}

func (phpImporter) Stream(ctx context.Context, sources []importer.SourceFile, options importer.Options) iter.Seq2[importer.Event, error] {
	return func(yield func(importer.Event, error) bool) {
		options := options.WithContext(ctx)
		if err := ctx.Err(); err != nil {
			yield(importer.Event{}, err)
			return
		}
		sorted := append([]importer.SourceFile(nil), sources...)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })

		var parsed []*phpSource
		for _, source := range sorted {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			if strings.ToLower(filepath.Ext(source.Path)) != ".php" || isIgnoredPHPPath(source.Path) || isGeneratedPHP(source.Content) {
				continue
			}
			tokens, err := lexPHP(source.Content)
			if err != nil {
				yield(importer.Event{}, fmt.Errorf("parsing %s: %w", source.Path, err))
				return
			}
			if err := validatePHPDelimiters(tokens); err != nil {
				yield(importer.Event{}, fmt.Errorf("parsing %s: %w", source.Path, err))
				return
			}
			file := &phpSource{
				path: filepath.ToSlash(source.Path), outputPath: phpOutputPath(source.Path),
				uses: make(map[string]string),
			}
			parser := phpParser{source: source.Content, tokens: tokens, file: file}
			parser.parseFile(0, len(tokens))
			for _, decl := range file.decls {
				decl.outputPath = file.outputPath
			}
			parsed = append(parsed, file)
		}

		world := &phpWorld{declared: make(map[string]*phpDecl), externOwner: make(map[string]string)}
		for _, file := range parsed {
			for _, decl := range file.decls {
				world.declared[strings.ToLower(phpFQN(decl.namespace, decl.name))] = decl
			}
		}

		designs := make([]*phpDesign, 0, len(parsed))
		for _, file := range parsed {
			design := &phpDesign{
				source: file, externs: make(map[string]string), usedExternal: make(map[string]string), includes: make(map[string]bool),
			}
			collectPHPDesignTypes(design, world)
			designs = append(designs, design)
		}
		assignPHPExternOwners(designs, world)

		for _, design := range designs {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			file := design.source
			inferPHPFile(file, options)
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			content := renderPHPDesign(design, world)
			if strings.TrimSpace(content) == "VERSION "+syntax.CurrentVersion {
				if !yield(importer.Event{Skipped: &importer.SkippedFile{Path: file.outputPath, Reason: "PHP file has no importable declarations"}}, nil) {
					return
				}
				continue
			}
			output := importer.GeneratedFile{Path: file.outputPath, Content: content, Sources: phpDeclarationSources(file)}
			if !yield(importer.Event{File: &output}, nil) {
				return
			}
		}

	}
}

func isIgnoredPHPPath(path string) bool {
	path = filepath.ToSlash(path)
	base := strings.ToLower(filepath.Base(path))
	if strings.HasSuffix(base, "test.php") || strings.HasSuffix(base, "tests.php") {
		return true
	}
	for _, part := range strings.Split(strings.ToLower(path), "/") {
		if part == "test" || part == "tests" || part == "fixtures" {
			return true
		}
	}
	return false
}

func isGeneratedPHP(content string) bool {
	lines := strings.Split(content, "\n")
	if len(lines) > 12 {
		lines = lines[:12]
	}
	header := strings.ToLower(strings.Join(lines, "\n"))
	return (strings.Contains(header, "generated") || strings.Contains(header, "autogenerated")) &&
		(strings.Contains(header, "do not edit") || strings.Contains(header, "don't edit"))
}

func phpOutputPath(path string) string {
	path = filepath.ToSlash(path)
	dir, base := filepath.Split(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	return filepath.ToSlash(filepath.Join(dir, lowerFirst(stem)+".bhaus"))
}

func phpFQN(namespace, name string) string {
	if namespace == "" {
		return strings.TrimPrefix(name, "\\")
	}
	return strings.Trim(namespace, "\\") + "\\" + strings.TrimPrefix(name, "\\")
}

func phpDesignName(namespace, name string) string {
	parts := strings.Split(strings.Trim(phpFQN(namespace, name), "\\"), "\\")
	if len(parts) > 1 && strings.EqualFold(parts[0], "App") {
		parts = parts[1:]
	}
	for i := range parts {
		parts[i] = exportedName(parts[i])
	}
	return strings.Join(parts, "/")
}

func renderPHPDesign(design *phpDesign, world *phpWorld) string {
	var b strings.Builder
	b.WriteString("VERSION " + syntax.CurrentVersion + "\n")
	for _, include := range sortedKeys(design.includes) {
		fmt.Fprintf(&b, "INCLUDE %s\n", include)
	}
	for _, decl := range design.source.decls {
		if decl.kind != "enum" && decl.kind != "trait" {
			continue
		}
		if decl.kind == "enum" && !decl.backedEnum && len(decl.enumCases) > 0 && len(decl.implements) == 0 && len(decl.methods) == 0 && len(decl.staticFuncs) == 0 {
			renderComments(&b, "", decl.comments)
			renderImportedEnum(&b, phpDesignName(decl.namespace, decl.name), decl.enumCases)
			continue
		}
		comment := fmt.Sprintf("PHP %s %s has no direct BHaus representation.", decl.kind, decl.name)
		if decl.kind == "enum" && len(decl.enumCases) > 0 {
			comment = fmt.Sprintf("PHP enum %s has cases: %s.", decl.name, strings.Join(decl.enumCases, ", "))
		}
		fmt.Fprintf(&b, "\n# %s\nEXTERN %s\n", comment, phpDesignName(decl.namespace, decl.name))
	}
	for _, name := range sortedKeys(design.externs) {
		fmt.Fprintf(&b, "\n# %s\nEXTERN %s\n", design.externs[name], name)
	}

	for _, decl := range design.source.decls {
		if decl.kind == "enum" || decl.kind == "trait" {
			continue
		}
		b.WriteString("\n")
		renderComments(&b, "", decl.comments)
		kind := "CLASS"
		if decl.kind == "interface" {
			kind = "PROTOCOL"
		}
		name := phpDesignName(decl.namespace, decl.name)
		fmt.Fprintf(&b, "%s %s", kind, name)
		if kind == "CLASS" && decl.extends != "" && !isPHPFrameworkBase(decl.extends) {
			fmt.Fprintf(&b, " EXTENDS %s", renderPHPType(decl.extends, decl.name+"Base", design, world))
		}
		if kind == "CLASS" && len(decl.implements) > 0 {
			var protocols []string
			for _, protocol := range decl.implements {
				protocols = append(protocols, renderPHPType(protocol, decl.name+"Protocol", design, world))
			}
			fmt.Fprintf(&b, " IMPLEMENTS %s", strings.Join(protocols, ", "))
		}
		b.WriteString(":\n")
		methodSet := make(map[string]bool)
		for _, method := range decl.methods {
			methodSet[memberName(method.name)] = true
		}
		for _, property := range decl.properties {
			if methodSet[memberName(property.name)] {
				continue
			}
			renderComments(&b, "    ", property.comments)
			typeName := renderPHPType(property.typeSource, decl.name+exportedName(property.name), design, world)
			fmt.Fprintf(&b, "    %s %s: %s\n", property.access, memberName(property.name), typeName)
		}
		for _, method := range decl.methods {
			renderPHPMethod(&b, method, decl.name, design, world)
		}
	}
	for _, decl := range design.source.decls {
		for _, function := range decl.staticFuncs {
			renderPHPFunction(&b, function, phpDesignName(decl.namespace, decl.name), design, world)
		}
	}
	for _, function := range design.source.functions {
		prefix := ""
		if design.source.namespace != "" {
			prefix = phpDesignName(design.source.namespace, "")
			prefix = strings.TrimSuffix(prefix, "/Value")
		}
		renderPHPFunction(&b, function, prefix, design, world)
	}
	return b.String()
}

func collectPHPDesignTypes(design *phpDesign, world *phpWorld) {
	for _, decl := range design.source.decls {
		if decl.kind == "enum" || decl.kind == "trait" {
			continue
		}
		if decl.extends != "" && !isPHPFrameworkBase(decl.extends) {
			renderPHPType(decl.extends, decl.name+"Base", design, world)
		}
		for _, name := range decl.implements {
			renderPHPType(name, decl.name+"Protocol", design, world)
		}
		for _, property := range decl.properties {
			renderPHPType(property.typeSource, decl.name+exportedName(property.name), design, world)
		}
		for _, call := range append(append([]phpCallable(nil), decl.methods...), decl.staticFuncs...) {
			collectPHPCallableTypes(call, decl.name, design, world)
		}
	}
	for _, call := range design.source.functions {
		collectPHPCallableTypes(call, "", design, world)
	}
}

func assignPHPExternOwners(designs []*phpDesign, world *phpWorld) {
	for _, design := range designs {
		for name := range design.usedExternal {
			owner, exists := world.externOwner[name]
			if !exists || design.source.outputPath < owner {
				world.externOwner[name] = design.source.outputPath
			}
		}
	}
	for _, design := range designs {
		for name, comment := range design.usedExternal {
			owner := world.externOwner[name]
			if owner == design.source.outputPath {
				design.externs[name] = comment
			} else if owner != "" {
				design.includes[relativePHPInclude(design.source.outputPath, owner)] = true
			}
		}
	}
}

func collectPHPCallableTypes(call phpCallable, owner string, design *phpDesign, world *phpWorld) {
	for _, param := range call.params {
		renderPHPParamType(param.typeSource, owner+exportedName(call.name)+exportedName(param.name), design, world)
	}
	if call.resultSource != "" {
		renderPHPType(call.resultSource, owner+exportedName(call.name)+"Result", design, world)
	}
}

func renderPHPMethod(b *strings.Builder, call phpCallable, owner string, design *phpDesign, world *phpWorld) {
	renderComments(b, "    ", call.comments)
	params := renderPHPParams(call.params, owner+exportedName(call.name), design, world)
	result := renderPHPType(call.resultSource, owner+exportedName(call.name)+"Result", design, world)
	override := ""
	if call.isOverride {
		override = "OVERRIDE "
	}
	fmt.Fprintf(b, "    %s%s %s(%s)%s\n", override, call.access, memberName(call.name), params, resultSuffix(result))
	for _, intent := range call.intents {
		fmt.Fprintf(b, "        > %s\n", intent)
	}
}

func renderPHPFunction(b *strings.Builder, call phpCallable, prefix string, design *phpDesign, world *phpWorld) {
	b.WriteString("\n")
	renderComments(b, "", call.comments)
	name := memberName(call.name)
	if prefix != "" {
		name = strings.TrimSuffix(prefix, "/") + "/" + name
	}
	owner := ""
	if call.isStatic {
		if slash := strings.LastIndex(prefix, "/"); slash >= 0 {
			owner = prefix[slash+1:]
		} else {
			owner = prefix
		}

		renderComments(b, "", []string{"static"})
	}
	hint := owner + exportedName(call.name)
	params := renderPHPParams(call.params, hint, design, world)
	result := renderPHPType(call.resultSource, hint+"Result", design, world)
	fmt.Fprintf(b, "FUNCTION %s(%s)%s\n", name, params, resultSuffix(result))
	for _, intent := range call.intents {
		fmt.Fprintf(b, "    > %s\n", intent)
	}
}

func renderPHPParams(params []phpParameter, hint string, design *phpDesign, world *phpWorld) string {
	out := make([]string, 0, len(params))
	for _, param := range params {
		typeName := renderPHPParamType(param.typeSource, hint+exportedName(param.name), design, world)
		if param.name == "" {
			out = append(out, typeName)
		} else {
			out = append(out, memberName(param.name)+": "+typeName)
		}
	}
	return strings.Join(out, ", ")
}

func renderPHPParamType(source, hint string, design *phpDesign, world *phpWorld) string {
	if strings.TrimSpace(source) == "" {
		source = "mixed"
	}
	return renderPHPType(source, hint, design, world)
}

func renderPHPType(source, hint string, design *phpDesign, world *phpWorld) string {
	source = normalizePHPType(source)
	if source == "" || strings.EqualFold(source, "void") || strings.EqualFold(source, "never") {
		return ""
	}
	optional := strings.HasPrefix(source, "?")
	source = strings.TrimPrefix(source, "?")
	if strings.ContainsAny(source, "{}") {
		name := exportedName(hint) + "Shape"
		design.usedExternal[name] = fmt.Sprintf("%s represents the PHP array shape %s, which has no direct BHaus representation.", name, source)
		return optionalPHPType(name, optional)
	}
	parts := splitPHPType(source, '|')
	var nonNull []string
	for _, part := range parts {
		if strings.EqualFold(strings.TrimSpace(part), "null") {
			optional = true
		} else {
			nonNull = append(nonNull, part)
		}
	}
	if len(nonNull) > 1 {
		if len(nonNull) > 2 {
			name := exportedName(hint) + "Union"
			design.usedExternal[name] = fmt.Sprintf("%s represents the PHP union %s, which BHaus cannot represent in full.", name, source)
			return optionalPHPType(name, optional)
		}
		left := renderPHPType(nonNull[0], hint+"Left", design, world)
		right := renderPHPType(nonNull[1], hint+"Right", design, world)
		return optionalPHPType(left+" | "+right, optional)
	}
	if len(nonNull) == 1 {
		source = strings.TrimSpace(nonNull[0])
	}
	if len(splitPHPType(source, '&')) > 1 {
		name := exportedName(hint) + "Intersection"
		design.usedExternal[name] = fmt.Sprintf("%s represents the PHP intersection type %s.", name, source)
		return optionalPHPType(name, optional)
	}
	if strings.HasSuffix(source, "[]") {
		item := renderPHPType(strings.TrimSpace(strings.TrimSuffix(source, "[]")), hint+"Item", design, world)
		return optionalPHPType("Array["+item+"]", optional)
	}
	if base, args, ok := splitPHPGeneric(source); ok {
		switch strings.ToLower(base) {
		case "array", "list", "iterable":
			items := splitPHPType(args, ',')
			item := items[len(items)-1]
			constructor := "Array"
			if strings.EqualFold(base, "iterable") {
				constructor = "Iterable"
			}
			return optionalPHPType(constructor+"["+renderPHPType(item, hint+"Item", design, world)+"]", optional)
		}
	}

	lower := strings.ToLower(strings.TrimPrefix(source, "\\"))
	switch lower {
	case "string":
		return optionalPHPType("String", optional)
	case "bool", "boolean", "true", "false":
		return optionalPHPType("Boolean", optional)
	case "int", "integer":
		return optionalPHPType("Integer", optional)
	case "float", "double":
		return optionalPHPType("Float", optional)
	case "array", "iterable":
		name := "PHP/Value"
		design.usedExternal[name] = "PHP/Value represents an element whose PHP array type is not documented."
		constructor := "Array"
		if lower == "iterable" {
			constructor = "Iterable"
		}
		return optionalPHPType(constructor+"["+name+"]", optional)
	case "mixed":
		name := "PHP/Value"
		design.usedExternal[name] = "PHP/Value represents a PHP value whose concrete shape is not declared."
		return optionalPHPType(name, optional)
	case "object", "callable", "resource":
		name := "PHP/" + exportedName(lower)
		design.usedExternal[name] = fmt.Sprintf("%s represents the PHP %s type, whose concrete shape is not declared.", name, lower)
		return optionalPHPType(name, optional)
	case "self", "static":
		for _, decl := range design.source.decls {
			if strings.HasPrefix(hint, decl.name) {
				return optionalPHPType(phpDesignName(decl.namespace, decl.name), optional)
			}
		}
	case "parent":
		for _, decl := range design.source.decls {
			if strings.HasPrefix(hint, decl.name) && decl.extends != "" {
				return optionalPHPType(renderPHPType(decl.extends, hint, design, world), optional)
			}
		}
	}

	fqn := resolvePHPName(source, design.source)
	if decl := world.declared[strings.ToLower(fqn)]; decl != nil {
		if decl.outputPath != design.source.outputPath {
			design.includes[relativePHPInclude(design.source.outputPath, decl.outputPath)] = true
		}
		return optionalPHPType(phpDesignName(decl.namespace, decl.name), optional)
	}
	name := phpDesignName("", fqn)
	design.usedExternal[name] = fmt.Sprintf("PHP type %s is defined outside this design.", strings.TrimPrefix(fqn, "\\"))
	return optionalPHPType(name, optional)
}

func normalizePHPType(source string) string {
	source = strings.TrimSpace(source)
	source = strings.TrimPrefix(source, "readonly ")
	return strings.ReplaceAll(source, " ", "")
}

func splitPHPType(source string, separator rune) []string {
	depth := 0
	start := 0
	var out []string
	for i, r := range source {
		switch r {
		case '<', '(', '[', '{':
			depth++
		case '>', ')', ']', '}':
			depth--
		default:
			if r == separator && depth == 0 {
				out = append(out, strings.TrimSpace(source[start:i]))
				start = i + utf8.RuneLen(r)
			}
		}
	}
	return append(out, strings.TrimSpace(source[start:]))
}

func splitPHPGeneric(source string) (string, string, bool) {
	open := strings.Index(source, "<")
	if open < 1 || !strings.HasSuffix(source, ">") {
		return "", "", false
	}
	return strings.TrimSpace(source[:open]), strings.TrimSpace(source[open+1 : len(source)-1]), true
}

func optionalPHPType(name string, optional bool) string {
	if optional && name != "" && !strings.HasPrefix(name, "?") {
		return "?" + name
	}
	return name
}

func resolvePHPName(source string, file *phpSource) string {
	source = strings.TrimSpace(source)
	if strings.HasPrefix(source, "\\") {
		return strings.TrimPrefix(source, "\\")
	}
	parts := strings.Split(source, "\\")
	if imported := file.uses[strings.ToLower(parts[0])]; imported != "" {
		if len(parts) > 1 {
			return imported + "\\" + strings.Join(parts[1:], "\\")
		}
		return imported
	}
	return phpFQN(file.namespace, source)
}

func relativePHPInclude(from, to string) string {
	rel, err := filepath.Rel(filepath.Dir(filepath.FromSlash(from)), filepath.FromSlash(to))
	if err != nil {
		return to
	}
	return filepath.ToSlash(rel)
}

func isPHPFrameworkBase(source string) bool {
	base := source
	if slash := strings.LastIndex(base, "\\"); slash >= 0 {
		base = base[slash+1:]
	}
	return base == "Model" || base == "Controller" || base == "Command" || base == "EntityRepository"
}

type phpParser struct {
	source string
	tokens []phpToken
	file   *phpSource
}

func (p *phpParser) parseFile(start, end int) {
	var comments []string
	for i := start; i < end; {
		if p.tokens[i].kind == phpComment {
			comments = append(comments, phpCommentLines(p.tokens[i].text)...)
			i++
			continue
		}
		if tokenIs(p.tokens[i], "namespace") {
			nameStart := i + 1
			stop := nextPHPToken(p.tokens, nameStart, end, ";", "{")
			p.file.namespace = phpTokensText(p.tokens[nameStart:stop])
			if stop < end && tokenIs(p.tokens[stop], "{") {
				close := matchingPHPToken(p.tokens, stop, "{", "}")
				p.parseFile(stop+1, close)
				i = close + 1
			} else {
				i = stop + 1
			}
			comments = nil
			continue
		}
		if tokenIs(p.tokens[i], "use") {
			stop := nextPHPToken(p.tokens, i+1, end, ";")
			p.parseUse(i+1, stop)
			i = stop + 1
			comments = nil
			continue
		}
		j := skipPHPAttributesAndModifiers(p.tokens, i, end)
		if j < end && (tokenIs(p.tokens[j], "class") || tokenIs(p.tokens[j], "interface") || tokenIs(p.tokens[j], "trait") || tokenIs(p.tokens[j], "enum")) {
			decl, next := p.parseDecl(j, end, comments)
			if decl != nil {
				p.file.decls = append(p.file.decls, decl)
			}
			i, comments = next, nil
			continue
		}
		if j < end && tokenIs(p.tokens[j], "function") {
			call, next := p.parseCallable(j, end, comments, "PUBLIC")
			if call.name != "" {
				p.file.functions = append(p.file.functions, call)
			}
			i, comments = next, nil
			continue
		}
		comments = nil
		i++
	}
}

func (p *phpParser) parseUse(start, end int) {
	if start < end && (tokenIs(p.tokens[start], "function") || tokenIs(p.tokens[start], "const")) {
		return
	}
	tokens := p.tokens[start:end]
	if open := tokenIndex(tokens, "{"); open >= 0 {
		close := matchingPHPToken(tokens, open, "{", "}")
		prefix := strings.TrimSuffix(phpTokensText(tokens[:open]), "\\")
		for _, item := range splitPHPTokens(tokens[open+1:close], ",") {
			p.addUse(prefix, item)
		}
		return
	}
	for _, item := range splitPHPTokens(tokens, ",") {
		p.addUse("", item)
	}
}

func (p *phpParser) addUse(prefix string, item []phpToken) {
	as := tokenIndex(item, "as")
	nameTokens := item
	alias := ""
	if as >= 0 {
		nameTokens = item[:as]
		if as+1 < len(item) {
			alias = item[as+1].text
		}
	}
	name := strings.TrimPrefix(strings.TrimSpace(phpTokensText(nameTokens)), "\\")
	if prefix != "" {
		name = prefix + "\\" + name
	}
	if alias == "" {
		parts := strings.Split(name, "\\")
		alias = parts[len(parts)-1]
	}
	p.file.uses[strings.ToLower(alias)] = name
}

func (p *phpParser) parseDecl(at, end int, comments []string) (*phpDecl, int) {
	decl, next := p.parseDeclContent(at, end, comments)
	if decl != nil {
		var text strings.Builder
		for _, token := range p.tokens[at:next] {
			fmt.Fprintf(&text, "%d:%s\n", token.kind, token.text)
		}
		decl.source = fmt.Sprint(comments) + text.String()
	}
	return decl, next
}

func (p *phpParser) parseDeclContent(at, end int, comments []string) (*phpDecl, int) {
	kind := strings.ToLower(p.tokens[at].text)
	if at+1 >= end || p.tokens[at+1].kind != phpIdentifier {
		return nil, at + 1
	}
	decl := &phpDecl{kind: kind, name: p.tokens[at+1].text, namespace: p.file.namespace, comments: phpOrdinaryComments(comments)}
	open := nextPHPToken(p.tokens, at+2, end, "{")
	if open >= end {
		return decl, end
	}
	header := p.tokens[at+2 : open]
	decl.backedEnum = kind == "enum" && tokenIndex(header, ":") >= 0
	if idx := tokenIndex(header, "extends"); idx >= 0 && idx+1 < len(header) {
		stop := len(header)
		if impl := tokenIndex(header[idx+1:], "implements"); impl >= 0 {
			stop = idx + 1 + impl
		}
		decl.extends = phpTokensText(header[idx+1 : stop])
	}
	if idx := tokenIndex(header, "implements"); idx >= 0 {
		for _, item := range splitPHPTokens(header[idx+1:], ",") {
			decl.implements = append(decl.implements, phpTokensText(item))
		}
	}
	close := matchingPHPToken(p.tokens, open, "{", "}")
	p.parseMembers(decl, open+1, close)
	return decl, close + 1
}

func (p *phpParser) parseMembers(decl *phpDecl, start, end int) {
	var comments []string
	for i := start; i < end; {
		if p.tokens[i].kind == phpComment {
			comments = append(comments, phpCommentLines(p.tokens[i].text)...)
			i++
			continue
		}
		j := skipPHPAttributesAndModifiers(p.tokens, i, end)
		if j < end && tokenIs(p.tokens[j], "case") && decl.kind == "enum" {
			if j+1 < end {
				decl.enumCases = append(decl.enumCases, memberName(p.tokens[j+1].text))
			}
			i = nextPHPToken(p.tokens, j+1, end, ";") + 1
			comments = nil
			continue
		}
		if j < end && tokenIs(p.tokens[j], "function") {
			access := phpAccess(p.tokens[i:j], decl.kind == "interface")
			call, next := p.parseCallable(j, end, comments, access)
			call.isStatic = tokensContain(p.tokens[i:j], "static")
			call.isOverride = phpCommentsContainAttribute(p.tokens[i:j], "override")
			if strings.EqualFold(call.name, "__construct") {
				for _, property := range promotedPHPProperties(p.tokens, j, next, comments) {
					decl.properties = appendPHPProperty(decl.properties, property)
				}
			} else if call.name != "" && call.isStatic {
				decl.staticFuncs = append(decl.staticFuncs, call)
			} else if call.name != "" {
				decl.methods = append(decl.methods, call)
			}
			i, comments = next, nil
			continue
		}
		stop := nextTopLevelPHPToken(p.tokens, i, end, ";", "{")
		if stop >= end {
			break
		}
		if tokenIs(p.tokens[stop], "{") { // Trait use adaptation or an unknown member block.
			stop = matchingPHPToken(p.tokens, stop, "{", "}")
			i, comments = stop+1, nil
			continue
		}
		segment := p.tokens[i:stop]
		if properties := parsePHPProperties(segment, comments); len(properties) > 0 {
			for _, property := range properties {
				decl.properties = appendPHPProperty(decl.properties, property)
			}
		}
		i, comments = stop+1, nil
	}
}

func (p *phpParser) parseCallable(at, end int, comments []string, access string) (phpCallable, int) {
	call, next := p.parseCallableContent(at, end, comments, access)
	// Token offsets are excluded so unrelated insertions do not select this declaration.
	var text strings.Builder
	for _, token := range p.tokens[at:next] {
		fmt.Fprintf(&text, "%d:%s\n", token.kind, token.text)
	}
	call.source = fmt.Sprint(comments) + text.String()
	return call, next
}

func (p *phpParser) parseCallableContent(at, end int, comments []string, access string) (phpCallable, int) {
	call := phpCallable{access: access}
	i := at + 1
	if i < end && tokenIs(p.tokens[i], "&") {
		i++
	}
	if i >= end || p.tokens[i].kind != phpIdentifier {
		return call, i
	}
	call.name = p.tokens[i].text
	open := nextPHPToken(p.tokens, i+1, end, "(")
	if open >= end {
		return call, end
	}
	close := matchingPHPToken(p.tokens, open, "(", ")")
	call.params = parsePHPParameters(p.tokens[open+1 : close])
	for i := range call.params {
		if call.params[i].typeSource == "" {
			call.params[i].typeSource = phpDocType(comments, "param", call.params[i].name)
		}
	}
	i = close + 1
	if i < end && tokenIs(p.tokens[i], ":") {
		typeStart := i + 1
		i = nextTopLevelPHPToken(p.tokens, typeStart, end, "{", ";")
		call.resultSource = phpTokensText(p.tokens[typeStart:i])
	} else {
		i = nextTopLevelPHPToken(p.tokens, i, end, "{", ";")
	}
	if call.resultSource == "" {
		call.resultSource = phpDocType(comments, "return", "")
	}
	bodyComments := []string(nil)
	bodyTokens := []phpToken(nil)
	bodySource := ""
	next := i + 1
	if i < end && tokenIs(p.tokens[i], "{") {
		bodyEnd := matchingPHPToken(p.tokens, i, "{", "}")
		bodyTokens = p.tokens[i+1 : bodyEnd]
		// Preserve whitespace, comments and literal contents for inference.
		bodySource = p.source[p.tokens[i].start+1 : p.tokens[bodyEnd].start]
		for _, token := range bodyTokens {
			if token.kind == phpComment {
				bodyComments = append(bodyComments, phpCommentLines(token.text)...)
			}
		}
		next = bodyEnd + 1
	}
	call.comments = phpOrdinaryComments(comments)
	call.body = bodySource
	call.intents = phpCallableIntents(call, comments, bodyComments, bodySource, nil)
	return call, next
}

func parsePHPProperties(tokens []phpToken, comments []string) []phpProperty {
	if tokensContain(tokens, "const") || tokensContain(tokens, "use") || tokensContain(tokens, "function") {
		return nil
	}
	firstVar := -1
	for i, token := range tokens {
		if token.kind == phpVariable {
			firstVar = i
			break
		}
	}
	if firstVar < 0 {
		return nil
	}
	access := phpAccess(tokens[:firstVar], false)
	typeTokens := removePHPModifiers(tokens[:firstVar])
	typeSource := phpTokensText(typeTokens)
	if docType := phpDocType(comments, "var", ""); docType != "" {
		typeSource = docType
	} else if typeSource == "" {
		typeSource = inferPHPPropertyType(tokens[firstVar+1:])
	}
	var out []phpProperty
	for _, token := range tokens[firstVar:] {
		if token.kind == phpVariable {
			out = append(out, phpProperty{name: strings.TrimPrefix(token.text, "$"), access: access, typeSource: typeSource, comments: phpOrdinaryComments(comments)})
		}
	}
	return out
}

func inferPHPPropertyType(tokens []phpToken) string {
	if equal := tokenIndex(tokens, "="); equal >= 0 && equal+1 < len(tokens) {
		value := tokens[equal+1]
		switch value.kind {
		case phpString:
			return "string"
		case phpNumber:
			if strings.Contains(value.text, ".") {
				return "float"
			}
			return "int"
		case phpIdentifier:
			if tokenIs(value, "true") || tokenIs(value, "false") {
				return "bool"
			}
		case phpSymbol:
			if tokenIs(value, "[") {
				return "array"
			}
		}
	}
	return "mixed"
}

func appendPHPProperty(properties []phpProperty, property phpProperty) []phpProperty {
	for i := range properties {
		if properties[i].name == property.name {
			if properties[i].typeSource == "" {
				properties[i].typeSource = property.typeSource
			}
			return properties
		}
	}
	return append(properties, property)
}

func promotedPHPProperties(tokens []phpToken, functionAt, end int, comments []string) []phpProperty {
	open := nextPHPToken(tokens, functionAt+1, end, "(")
	if open >= end {
		return nil
	}
	close := matchingPHPToken(tokens, open, "(", ")")
	var out []phpProperty
	for _, item := range splitPHPTokens(tokens[open+1:close], ",") {
		varIndex := firstPHPKind(item, phpVariable)
		if varIndex < 0 || !tokensContainAny(item[:varIndex], "public", "protected", "private") {
			continue
		}
		out = append(out, phpProperty{
			name: strings.TrimPrefix(item[varIndex].text, "$"), access: phpAccess(item[:varIndex], false),
			typeSource: phpTokensText(removePHPModifiers(item[:varIndex])), comments: phpOrdinaryComments(comments),
		})
	}
	return out
}

func parsePHPParameters(tokens []phpToken) []phpParameter {
	var out []phpParameter
	for _, item := range splitPHPTokens(tokens, ",") {
		if equal := tokenIndex(item, "="); equal >= 0 {
			item = item[:equal]
		}
		varIndex := firstPHPKind(item, phpVariable)
		if varIndex < 0 {
			continue
		}
		typeTokens := removePHPModifiers(item[:varIndex])
		out = append(out, phpParameter{name: strings.TrimPrefix(item[varIndex].text, "$"), typeSource: phpTokensText(typeTokens)})
	}
	return out
}

func phpAccess(tokens []phpToken, interfaceMember bool) string {
	for _, token := range tokens {
		switch strings.ToLower(token.text) {
		case "private":
			return "PRIVATE"
		case "protected":
			return "PROTECTED"
		case "public":
			return "PUBLIC"
		case "var":
			return "PRIVATE"
		}
	}
	return "PUBLIC"
}

func removePHPModifiers(tokens []phpToken) []phpToken {
	var out []phpToken
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if tokenIs(token, "#[") {
			close := matchingPHPToken(tokens, i, "[", "]")
			if close < len(tokens) {
				i = close
				continue
			}
		}
		if token.kind == phpComment || tokensContainWord([]string{"public", "protected", "private", "static", "readonly", "final", "abstract", "var", "&", "..."}, token.text) {
			continue
		}
		out = append(out, token)
	}
	return out
}

func phpCallableIntents(call phpCallable, comments, bodyComments []string, body string, resolver *importer.IntentResolver) []string {
	var intents []string
	for _, line := range append(append([]string(nil), comments...), bodyComments...) {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "todo:"):
			intents = appendUniqueStrings(intents, imperativeIntent(strings.TrimSpace(trimmed[len("TODO:"):]), call.name, call.resultSource != ""))
		case strings.HasPrefix(lower, "intent:"):
			intents = appendUniqueStrings(intents, imperativeIntent(strings.TrimSpace(trimmed[len("Intent:"):]), call.name, call.resultSource != ""))
		case strings.HasPrefix(trimmed, ">"):
			intents = appendUniqueStrings(intents, imperativeIntent(strings.TrimSpace(strings.TrimPrefix(trimmed, ">")), call.name, call.resultSource != ""))
		}
	}
	for _, line := range phpOrdinaryComments(comments) {
		if intent := derivedImperativeIntent(line, call.name, call.resultSource != ""); intent != "" {
			intents = appendUniqueStrings(intents, intent)
		}
	}
	inferredIntents := inferPHPIntents(call, body, resolver)
	if len(inferredIntents) > 0 {
		intents = append(intents, inferredIntents...)
	}

	return intents
}

func inferPHPIntents(call phpCallable, body string, resolver *importer.IntentResolver) []string {
	if resolver == nil || strings.TrimSpace(body) == "" {
		return nil
	}

	intents, err := resolver.Resolve(&body)
	if err != nil {
		return nil
	}

	return intents
}

func splitPHPNameWords(name string) []string {
	var words []string
	start := 0
	for i, r := range name {
		if i > 0 && unicode.IsUpper(r) {
			words = append(words, strings.ToLower(name[start:i]))
			start = i
		}
	}
	return append(words, strings.ToLower(name[start:]))
}

func phpCommentsContainAttribute(tokens []phpToken, name string) bool {
	for _, token := range tokens {
		if strings.Contains(strings.ToLower(token.text), strings.ToLower(name)) {
			return true
		}
	}
	return false
}

func phpCommentLines(comment string) []string {
	comment = strings.TrimPrefix(comment, "//")
	comment = strings.TrimPrefix(comment, "#")
	comment = strings.TrimPrefix(comment, "/*")
	comment = strings.TrimSuffix(comment, "*/")
	var lines []string
	for _, line := range strings.Split(comment, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "*"))
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func phpOrdinaryComments(lines []string) []string {
	var out []string
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		lower := strings.ToLower(trimmed)
		if trimmed == "" || strings.HasPrefix(trimmed, "@") || strings.HasPrefix(trimmed, ">") || strings.HasPrefix(lower, "todo:") || strings.HasPrefix(lower, "intent:") {
			continue
		}
		out = append(out, strings.TrimRight(trimmed, "."))
	}
	return out
}

func phpDocType(lines []string, tag, parameter string) string {
	prefix := "@" + strings.ToLower(tag) + " "
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(strings.ToLower(line), prefix) {
			continue
		}
		value := strings.TrimSpace(line[len(prefix):])
		if value == "" {
			continue
		}
		depth := 0
		for i, r := range value {
			switch r {
			case '<', '(', '[', '{':
				depth++
			case '>', ')', ']', '}':
				depth--
			case ' ', '\t':
				if depth == 0 {
					value = value[:i]
					goto parsedType
				}
			}
		}
	parsedType:
		if parameter == "" || docBlockParameterMatches(line, parameter) {
			return value
		}
	}
	return ""
}

func docBlockParameterMatches(line, parameter string) bool {
	for _, field := range strings.Fields(line) {
		if strings.HasPrefix(field, "$") {
			return strings.TrimPrefix(field, "$") == parameter
		}
	}
	return false
}

func lexPHP(source string) ([]phpToken, error) {
	var tokens []phpToken
	for i := 0; i < len(source); {
		r, size := utf8.DecodeRuneInString(source[i:])
		if unicode.IsSpace(r) {
			i += size
			continue
		}
		if strings.HasPrefix(source[i:], "<?php") {
			i += len("<?php")
			continue
		}
		if strings.HasPrefix(source[i:], "<?=") {
			i += len("<?=")
			continue
		}
		if strings.HasPrefix(source[i:], "?>") {
			i += 2
			continue
		}
		if strings.HasPrefix(source[i:], "//") || (source[i] == '#' && !strings.HasPrefix(source[i:], "#[")) {
			start := i
			for i < len(source) && source[i] != '\n' {
				i++
			}
			tokens = append(tokens, phpToken{start: start, kind: phpComment, text: source[start:i]})
			continue
		}
		if strings.HasPrefix(source[i:], "/*") {
			start := i
			end := strings.Index(source[i+2:], "*/")
			if end < 0 {
				return nil, fmt.Errorf("unclosed block comment")
			}
			i += 2 + end + 2
			tokens = append(tokens, phpToken{start: start, kind: phpComment, text: source[start:i]})
			continue
		}
		if source[i] == '\'' || source[i] == '"' || source[i] == '`' {
			start, quote := i, source[i]
			i++
			for i < len(source) {
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == quote {
					i++
					break
				}
				i++
			}
			if i > len(source) || source[i-1] != quote {
				return nil, fmt.Errorf("unclosed string")
			}
			tokens = append(tokens, phpToken{start: start, kind: phpString, text: source[start:i]})
			continue
		}
		if strings.HasPrefix(source[i:], "<<<") {
			start := i
			lineEnd := strings.IndexByte(source[i:], '\n')
			if lineEnd < 0 {
				return nil, fmt.Errorf("unclosed heredoc")
			}
			header := strings.TrimSpace(source[i+3 : i+lineEnd])
			header = strings.Trim(header, "'\"")
			i += lineEnd + 1
			endMarker := "\n" + header
			end := strings.Index(source[i:], endMarker)
			if end < 0 {
				return nil, fmt.Errorf("unclosed heredoc %s", header)
			}
			i += end + len(endMarker)
			if i < len(source) && source[i] == ';' {
				i++
			}
			tokens = append(tokens, phpToken{start: start, kind: phpString, text: source[start:i]})
			continue
		}
		if source[i] == '$' {
			start := i
			i++
			for i < len(source) {
				r, size = utf8.DecodeRuneInString(source[i:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					break
				}
				i += size
			}
			tokens = append(tokens, phpToken{start: start, kind: phpVariable, text: source[start:i]})
			continue
		}
		if unicode.IsLetter(r) || r == '_' || r >= utf8.RuneSelf {
			start := i
			i += size
			for i < len(source) {
				r, size = utf8.DecodeRuneInString(source[i:])
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
					break
				}
				i += size
			}
			tokens = append(tokens, phpToken{start: start, kind: phpIdentifier, text: source[start:i]})
			continue
		}
		if unicode.IsDigit(r) {
			start := i
			i += size
			for i < len(source) && ((source[i] >= '0' && source[i] <= '9') || source[i] == '.') {
				i++
			}
			tokens = append(tokens, phpToken{start: start, kind: phpNumber, text: source[start:i]})
			continue
		}
		matched := ""
		for _, symbol := range []string{"?->", "...", "::", "->", "=>", "??", "#[", "**", "==", "!=", "<=", ">=", "&&", "||", "[]="} {
			if strings.HasPrefix(source[i:], symbol) {
				matched = symbol
				break
			}
		}
		if matched == "" {
			matched = source[i : i+size]
		}
		tokens = append(tokens, phpToken{start: i, kind: phpSymbol, text: matched})
		i += len(matched)
	}
	return tokens, nil
}

func validatePHPDelimiters(tokens []phpToken) error {
	type entry struct{ text string }
	var stack []entry
	pairs := map[string]string{")": "(", "]": "[", "}": "{"}
	for _, token := range tokens {
		if token.kind == phpString || token.kind == phpComment {
			continue
		}
		text := token.text
		if text == "#[" {
			text = "["
		}
		switch text {
		case "(", "[", "{":
			stack = append(stack, entry{text})
		case ")", "]", "}":
			if len(stack) == 0 || stack[len(stack)-1].text != pairs[text] {
				return fmt.Errorf("unexpected %q", text)
			}
			stack = stack[:len(stack)-1]
		}
	}
	if len(stack) > 0 {
		return fmt.Errorf("unclosed %q", stack[len(stack)-1].text)
	}
	return nil
}

func tokenIs(token phpToken, text string) bool { return strings.EqualFold(token.text, text) }

func tokenIndex(tokens []phpToken, text string) int {
	for i, token := range tokens {
		if tokenIs(token, text) {
			return i
		}
	}
	return -1
}

func tokensContain(tokens []phpToken, text string) bool { return tokenIndex(tokens, text) >= 0 }

func tokensContainAny(tokens []phpToken, values ...string) bool {
	for _, value := range values {
		if tokensContain(tokens, value) {
			return true
		}
	}
	return false
}

func tokensContainWord(values []string, value string) bool {
	for _, item := range values {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

func firstPHPKind(tokens []phpToken, kind phpTokenKind) int {
	for i, token := range tokens {
		if token.kind == kind {
			return i
		}
	}
	return -1
}

func nextPHPToken(tokens []phpToken, start, end int, wanted ...string) int {
	for i := start; i < end; i++ {
		if tokensContainWord(wanted, tokens[i].text) {
			return i
		}
	}
	return end
}

func nextTopLevelPHPToken(tokens []phpToken, start, end int, wanted ...string) int {
	depth := 0
	for i := start; i < end; i++ {
		switch tokens[i].text {
		case "(", "[", "#[":
			depth++
		case ")", "]":
			depth--
		}
		if depth == 0 && tokensContainWord(wanted, tokens[i].text) {
			return i
		}
	}
	return end
}

func matchingPHPToken(tokens []phpToken, open int, opener, closer string) int {
	depth := 0
	for i := open; i < len(tokens); i++ {
		text := tokens[i].text
		if opener == "[" && text == "#[" {
			text = "["
		}
		if text == opener {
			depth++
		} else if text == closer {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return len(tokens)
}

func splitPHPTokens(tokens []phpToken, separator string) [][]phpToken {
	depth, start := 0, 0
	var out [][]phpToken
	for i, token := range tokens {
		switch token.text {
		case "(", "[", "{", "<", "#[":
			depth++
		case ")", "]", "}", ">":
			depth--
		}
		if depth == 0 && tokenIs(token, separator) {
			out = append(out, tokens[start:i])
			start = i + 1
		}
	}
	return append(out, tokens[start:])
}

func skipPHPAttributesAndModifiers(tokens []phpToken, start, end int) int {
	i := start
	for i < end {
		if tokens[i].kind == phpComment {
			i++
			continue
		}
		if tokenIs(tokens[i], "#[") {
			close := matchingPHPToken(tokens, i, "[", "]")
			i = close + 1
			continue
		}
		if tokensContainWord([]string{"final", "abstract", "readonly", "public", "protected", "private", "static"}, tokens[i].text) {
			i++
			continue
		}
		break
	}
	return i
}

func phpTokensText(tokens []phpToken) string {
	var b strings.Builder
	for _, token := range tokens {
		if token.kind == phpComment {
			continue
		}
		b.WriteString(token.text)
	}
	return strings.TrimSpace(b.String())
}

// Inference runs just before the owning output is yielded, after structural
// indexing. A consumer can persist that output before the next file starts.
func inferPHPFile(file *phpSource, options importer.Options) {
	infer := func(call *phpCallable, owner string) {
		resolver := options.ResolverFor(file.outputPath, owner)
		if resolver == nil {
			resolver = options.ResolverFor(file.outputPath, owner+"/"+memberName(call.name))
		}
		call.intents = append(call.intents, inferPHPIntents(*call, call.body, resolver)...)
	}
	for _, decl := range file.decls {
		name := phpDesignName(decl.namespace, decl.name)
		for i := range decl.methods {
			infer(&decl.methods[i], name)
		}
		for i := range decl.staticFuncs {
			infer(&decl.staticFuncs[i], name)
		}
	}
	prefix := ""
	if file.namespace != "" {
		prefix = strings.TrimSuffix(phpDesignName(file.namespace, ""), "/Value") + "/"
	}
	for i := range file.functions {
		infer(&file.functions[i], prefix+memberName(file.functions[i].name))
	}
}
