package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

type importDesign struct {
	order  []string
	blocks map[string]string
}

func importDeclarationKey(decl ast.Decl) string {
	switch node := decl.(type) {
	case *ast.ClassDecl:
		return node.Name.String()
	case *ast.StructDecl:
		return node.Name.String()
	case *ast.ProtocolDecl:
		return node.Name.String()
	case *ast.EnumDecl:
		return node.Name.String()
	case *ast.FunctionDecl:
		return node.Name.String()
	case *ast.ExternDecl:
		return "extern:" + node.Name.String()
	case *ast.IncludeDecl:
		return "include:" + node.Pattern
	case *ast.VersionDecl:
		return "version"
	}
	return ""
}

// Split using the BHaus AST, preserving the original text and comments attached
// to each declaration. Never rewrite a design which cannot be parsed safely.
func splitImportDesign(content string) (importDesign, error) {
	result := importDesign{blocks: make(map[string]string)}
	if content == "" {
		return result, nil
	}
	file, err := parser.Parse("import.bhaus", content)
	if err != nil {
		return result, err
	}
	if len(file.Errors) > 0 {
		return result, fmt.Errorf("design contains syntax errors: %s", file.Errors[0].Message)
	}
	lines := strings.SplitAfter(content, "\n")
	offsets := []int{0}
	for _, line := range lines {
		offsets = append(offsets, offsets[len(offsets)-1]+len(line))
	}
	starts := make([]int, len(file.Decls))
	for i, decl := range file.Decls {
		line := int(decl.Pos().Line)
		lower := 0
		if i > 0 {
			lower = int(file.Decls[i-1].End().Line) + 1
		}
		for line > lower {
			text := strings.TrimSpace(lines[line-1])
			if text != "" && !strings.HasPrefix(text, "#") {
				break
			}
			line--
		}
		starts[i] = offsets[line]
	}
	for i, decl := range file.Decls {
		key := importDeclarationKey(decl)
		if key == "" {
			return result, fmt.Errorf("unsupported declaration in incremental design")
		}
		start := starts[i]
		if i == 0 {
			start = 0
		}
		end := len(content)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		if _, ok := result.blocks[key]; !ok {
			result.order = append(result.order, key)
		}
		result.blocks[key] += content[start:end]
	}
	if len(file.Decls) == 0 {
		result.order = append(result.order, "preamble")
		result.blocks["preamble"] = content
	}
	return result, nil
}

func importDirective(key string) bool {
	return key == "version" || strings.HasPrefix(key, "extern:") || strings.HasPrefix(key, "include:")
}

func renderImportDesign(design importDesign) string {
	var b strings.Builder
	endsWithNewline := true
	for _, key := range design.order {
		if text, ok := design.blocks[key]; ok && text != "" {
			if !endsWithNewline {
				b.WriteByte('\n')
			}
			b.WriteString(text)
			endsWithNewline = strings.HasSuffix(text, "\n")
		}
	}
	return b.String()
}

// Incremental updates replace complete declarations. Unchanged declarations and
// their user-written intents are carried over from the existing output verbatim.
func incrementalImport(before, after importer.Result, outDir string, selection map[string]map[string]bool) ([]importer.GeneratedFile, error) {
	oldFiles, newFiles := make(map[string]string), make(map[string]string)
	paths := make(map[string]bool)
	for _, file := range before.Files {
		oldFiles[file.Path] = file.Content
		paths[file.Path] = true
	}
	for _, file := range after.Files {
		newFiles[file.Path] = file.Content
		paths[file.Path] = true
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	var files []importer.GeneratedFile
	for _, path := range ordered {
		old, err := splitImportDesign(oldFiles[path])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		next, err := splitImportDesign(newFiles[path])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		changed := selection[path]
		if len(changed) == 0 {
			continue
		}
		var existing importDesign
		var original string
		if outDir != "" {
			content, e := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(path)))
			if e != nil && !os.IsNotExist(e) {
				return nil, e
			}
			if e == nil {
				original = string(content)
				existing, err = splitImportDesign(original)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", path, err)
				}
			}
		}
		if outDir != "" && existing.blocks == nil {
			// A new document needs all local declarations to remain self-contained.
			if content, ok := newFiles[path]; ok {
				files = append(files, importer.GeneratedFile{Path: path, Content: content})
			}
			continue
		}
		if existing.blocks == nil {
			existing = importDesign{blocks: make(map[string]string)}
			for _, key := range next.order {
				if importDirective(key) || changed[key] {
					existing.order = append(existing.order, key)
					existing.blocks[key] = next.blocks[key]
				}
			}
			for _, key := range old.order {
				if changed[key] && next.blocks[key] == "" && !importDirective(key) {
					fmt.Fprintf(os.Stderr, "removed %s from %s\n", key, path)
				}
			}
		} else {
			for key := range changed {
				text, ok := next.blocks[key]
				if !ok {
					delete(existing.blocks, key)
				} else {
					existing.blocks[key] = text
				}
			}
			seen := make(map[string]bool)
			for _, key := range existing.order {
				seen[key] = true
			}
			for _, key := range next.order {
				if changed[key] && !seen[key] {
					existing.order = append(existing.order, key)
				}
			}
			// If the final source declaration disappeared, retain the document version.
			if _, ok := existing.blocks["version"]; !ok && old.blocks["version"] != "" {
				existing.blocks["version"] = old.blocks["version"]
			}
		}
		content := renderImportDesign(existing)
		if content != original {
			files = append(files, importer.GeneratedFile{Path: path, Content: content})
		}
	}
	return files, nil
}

func changedImportDeclarations(before, after importer.Result) (map[string]map[string]bool, error) {
	oldFiles, newFiles := make(map[string]string), make(map[string]string)
	paths := make(map[string]bool)
	for _, file := range before.Files {
		oldFiles[file.Path] = file.Content
		paths[file.Path] = true
	}
	for _, file := range after.Files {
		newFiles[file.Path] = file.Content
		paths[file.Path] = true
	}
	selection := make(map[string]map[string]bool)
	for path := range paths {
		old, err := splitImportDesign(oldFiles[path])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		next, err := splitImportDesign(newFiles[path])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		changed := make(map[string]bool)
		for key, text := range old.blocks {
			if next.blocks[key] != text {
				changed[key] = true
			}
		}
		for key, text := range next.blocks {
			if old.blocks[key] != text {
				changed[key] = true
			}
		}
		for key, text := range before.Sources[path] {
			if after.Sources[path][key] != text {
				changed[key] = true
			}
		}
		for key, text := range after.Sources[path] {
			if before.Sources[path][key] != text {
				changed[key] = true
			}
		}
		// Ignore source declarations deliberately omitted by the language importer.
		for key := range changed {
			if _, a := old.blocks[key]; !a {
				if _, b := next.blocks[key]; !b {
					delete(changed, key)
				}
			}
		}
		if len(changed) > 0 {
			selection[path] = changed
		}
	}
	return selection, nil
}
