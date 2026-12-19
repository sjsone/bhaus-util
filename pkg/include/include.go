// Package include resolves INCLUDE directives to concrete file paths.
//
// The language server and CLI linter share pattern resolution relative to each document. Callers handle loading, recursion and storage.
package include

import (
	"path/filepath"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/syntax/keyword"
	"github.com/sjsone/bhaus-util/pkg/util"
)

// Match returns the absolute filesystem paths of the files that the document at fileURI directly includes. It globs patterns relative to the document's own directory. The returned slice has no duplicates and keeps first-seen order. Match does not filter out the document's own path; callers already dedupe by URI.
func Match(fileURI, content string) []string {
	patterns := Patterns(content)
	if len(patterns) == 0 {
		return nil
	}

	filePath, err := util.FileURIToPath(fileURI)
	if err != nil {
		return nil
	}
	dir := filepath.Dir(filePath)

	var matches []string
	seen := make(map[string]bool)
	for _, pattern := range patterns {
		full := filepath.Join(dir, pattern)
		globbed, err := filepath.Glob(full)
		if err != nil {
			// Only ErrBadPattern can occur here. Skip a malformed pattern instead of failing the whole resolution.
			continue
		}
		for _, m := range globbed {
			if seen[m] {
				continue
			}
			seen[m] = true
			matches = append(matches, m)
		}
	}
	return matches
}

// Patterns extracts the glob patterns from the INCLUDE directives in content. If a wildcard pattern lacks a .bhaus extension, Patterns appends one. This makes "INCLUDE types/*" resolve the same as "INCLUDE types/*.bhaus".
func Patterns(content string) []string {
	var patterns []string
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		prefix := keyword.Include + " "
		if !strings.HasPrefix(trimmed, prefix) {
			continue
		}
		pattern := strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
		if pattern == "" {
			continue
		}
		if !strings.HasSuffix(pattern, ".bhaus") && strings.Contains(pattern, "*") {
			pattern += ".bhaus"
		}
		patterns = append(patterns, pattern)
	}
	return patterns
}
