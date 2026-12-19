package mcp

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

// glob expands one INCLUDE relative to the workspace, inspecting directories through os.Root instead of filepath.Glob (which operates on the host filesystem).
func (w *workspaceFS) glob(pattern string) ([]string, *tools.Failure) {
	pattern, problem := localPath(pattern)
	if problem != nil {
		return nil, problem
	}
	matches := []string{"."}
	for _, part := range strings.Split(filepath.ToSlash(pattern), "/") {
		next := make([]string, 0)
		for _, parent := range matches {
			resolved, problem := w.resolve(parent)
			if problem != nil {
				return nil, problem
			}
			if !strings.ContainsAny(part, "*?[") {
				candidate := filepath.Join(resolved, part)
				if _, err := w.root.Lstat(candidate); err == nil {
					next = append(next, candidate)
				} else if !os.IsNotExist(err) {
					return nil, failure("file_unreadable", "%v", err)
				}
				continue
			}
			dir, err := w.root.Open(resolved)
			if err != nil {
				return nil, failure("file_unreadable", "%v", err)
			}
			entries, readErr := dir.ReadDir(-1)
			dir.Close()
			if readErr != nil {
				return nil, failure("file_unreadable", "%v", readErr)
			}
			for _, entry := range entries {
				matched, err := filepath.Match(part, entry.Name())
				if err != nil {
					return nil, failure("invalid_path", "invalid INCLUDE pattern")
				}
				if matched {
					next = append(next, filepath.Join(resolved, entry.Name()))
				}
			}
		}
		matches = next
	}
	sort.Strings(matches)
	return matches, nil
}

const lintURIPrefix = "bhaus-mcp:///"

func (s *toolService) Lint(request tools.DesignRequest) any {
	path, content, problem := s.fs.read(request.Path)
	if problem != nil {
		return problem
	}
	rootURI := lintURIPrefix + path
	root, err := parser.Parse(rootURI, string(content))
	if err != nil {
		return failure("syntax_error", "%v", err)
	}
	result := tools.LintResult{Path: path, Revision: revision(content),
		Diagnostics: make([]tools.Diagnostic, 0), LoadedFiles: []string{path},
		IncludeIssues: make([]tools.IncludeIssue, 0), ContextComplete: true}
	files := map[string]*ast.File{rootURI: root}
	seen := map[string]bool{path: true}
	var loadIncludes func(string, *ast.File)
	loadIncludes = func(from string, file *ast.File) {
		for _, decl := range file.Decls {
			include, ok := decl.(*ast.IncludeDecl)
			if !ok {
				continue
			}
			issue := func(reason, message string) {
				result.ContextComplete = false
				result.IncludeIssues = append(result.IncludeIssues, tools.IncludeIssue{
					Location: location(from, include.Pos()), Pattern: include.Pattern, Reason: reason, Message: message,
				})
				if from == path && reason == "unmatched" {
					result.Diagnostics = append(result.Diagnostics, tools.Diagnostic{
						Location: location(from, include.Pos()), Severity: "error", Rule: "unmatched-include", Message: message,
					})
				}
			}
			if err := s.ctx.Err(); err != nil {
				issue("unreadable", "INCLUDE loading cancelled")
				return
			}
			pattern := include.Pattern
			if strings.Contains(pattern, "*") && !strings.HasSuffix(pattern, ".bhaus") {
				pattern += ".bhaus"
			}
			pattern = filepath.Join(filepath.Dir(filepath.FromSlash(from)), filepath.FromSlash(pattern))
			matches, problem := s.fs.glob(pattern)
			if problem != nil {
				reason := "unreadable"
				if problem.Code == "invalid_path" {
					reason = "outside_workspace"
				}
				issue(reason, problem.Message)
				continue
			}
			if len(matches) == 0 {
				issue("unmatched", "INCLUDE pattern does not match any files")
			}
			for _, match := range matches {
				name, data, problem := s.fs.read(match)
				if problem != nil {
					reason := "unreadable"
					if problem.Code == "invalid_path" {
						reason = "outside_workspace"
					}
					issue(reason, problem.Message)
					continue
				}
				if seen[name] {
					continue
				}
				seen[name] = true
				uri := lintURIPrefix + name
				parsed, err := parser.Parse(uri, string(data))
				if err != nil || len(parsed.Errors) > 0 {
					issue("invalid_syntax", "included document contains syntax errors: "+name)
					continue
				}
				files[uri] = parsed
				result.LoadedFiles = append(result.LoadedFiles, name)
				loadIncludes(name, parsed)
			}
		}
	}
	loadIncludes(path, root)
	// Non-file URIs keep the shared unmatched-INCLUDE rule from invoking a host filepath.Glob. The confined loader above supplies those diagnostics instead.
	for _, diagnostic := range lint.Check(files, rootURI) {
		result.Diagnostics = append(result.Diagnostics, tools.Diagnostic{
			Location: location(path, diagnostic.Span.Start), Severity: diagnostic.Severity.String(),
			Rule: diagnostic.Rule, Message: diagnostic.Message,
		})
	}
	sort.Strings(result.LoadedFiles)
	sort.SliceStable(result.Diagnostics, func(i, j int) bool {
		a, b := result.Diagnostics[i].Location, result.Diagnostics[j].Location
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Column < b.Column
	})
	return result
}
