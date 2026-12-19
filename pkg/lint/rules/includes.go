package rules

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/util"
)

func ruleUnmatchedInclude(c *context) []Diagnostic {
	filePath, err := util.FileURIToPath(c.uri)
	if err != nil {
		return nil
	}
	directory := filepath.Dir(filePath)
	var out []Diagnostic
	for _, declaration := range c.file.Decls {
		include, ok := declaration.(*ast.IncludeDecl)
		if !ok {
			continue
		}
		pattern := include.Pattern
		if strings.Contains(pattern, "*") && !strings.HasSuffix(pattern, ".bhaus") {
			pattern += ".bhaus"
		}
		fullPattern := filepath.Join(directory, pattern)
		matches, err := filepath.Glob(fullPattern)
		matched := err == nil && len(matches) > 0
		if !matched && err == nil {
			for uri := range c.files {
				candidatePath, pathErr := util.FileURIToPath(uri)
				if pathErr != nil {
					continue
				}
				matchesURI, matchErr := filepath.Match(fullPattern, candidatePath)
				if matchErr == nil && matchesURI {
					matched = true
					break
				}
			}
		}
		if !matched {
			out = append(out, Diagnostic{
				URI: c.uri, Span: include.Span(), Severity: Error, Rule: "unmatched-include",
				Message: fmt.Sprintf("include pattern %q does not match any files", include.Pattern),
			})
		}
	}
	return out
}
