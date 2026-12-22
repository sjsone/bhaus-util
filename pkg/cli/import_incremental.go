package cli

import (
	"fmt"
	"os"
	"path/filepath"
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

// mergeImportedFile updates one output without retaining other generated text.
// Unchanged declarations and their written intents retain their original bytes.
func mergeImportedFile(before, after *importer.GeneratedFile, outDir string, changed map[string]bool) (*importer.GeneratedFile, error) {
	if len(changed) == 0 {
		return nil, nil
	}
	path := ""
	oldText, nextText := "", ""
	if before != nil {
		path = before.Path
		oldText = before.Content
	}
	if after != nil {
		path = after.Path
		nextText = after.Content
	}
	old, err := splitImportDesign(oldText)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	next, err := splitImportDesign(nextText)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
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
		// New documents include all local declarations for type resolution.
		return after, nil
	}
	var removed []string
	for _, key := range old.order {
		if changed[key] && next.blocks[key] == "" && !importDirective(key) {
			removed = append(removed, key)
		}
	}
	if existing.blocks == nil {
		existing = importDesign{blocks: make(map[string]string)}
		for _, key := range next.order {
			if importDirective(key) || changed[key] {
				existing.order = append(existing.order, key)
				existing.blocks[key] = next.blocks[key]
			}
		}
	} else {
		for key := range changed {
			if text, ok := next.blocks[key]; ok {
				existing.blocks[key] = text
			} else {
				delete(existing.blocks, key)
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
	}
	// A removed final declaration leaves a valid, version-only design.
	if _, ok := existing.blocks["version"]; !ok && old.blocks["version"] != "" {
		existing.blocks["version"] = old.blocks["version"]
		if len(existing.order) == 0 {
			existing.order = append(existing.order, "version")
		}
	}
	content := renderImportDesign(existing)
	if content == original && len(removed) == 0 {
		return nil, nil
	}
	return &importer.GeneratedFile{Path: path, Content: content, Removed: removed}, nil
}

func changedImportDeclarations(before, after *importer.GeneratedFile) (map[string]bool, error) {
	oldText, nextText := "", ""
	var oldSources, nextSources map[string]string
	if before != nil {
		oldText = before.Content
		oldSources = before.Sources
	}
	if after != nil {
		nextText = after.Content
		nextSources = after.Sources
	}
	old, err := splitImportDesign(oldText)
	if err != nil {
		return nil, err
	}
	next, err := splitImportDesign(nextText)
	if err != nil {
		return nil, err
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
	for key, text := range oldSources {
		if nextSources[key] != text {
			changed[key] = true
		}
	}
	for key, text := range nextSources {
		if oldSources[key] != text {
			changed[key] = true
		}
	}
	for key := range changed {
		if _, a := old.blocks[key]; !a {
			if _, b := next.blocks[key]; !b {
				delete(changed, key)
			}
		}
	}
	return changed, nil
}
