package cli

import (
	"context"
	"fmt"
	"io"
	"iter"
	"os"
	"path/filepath"

	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/sjsone/bhaus-util/pkg/parser"
	"github.com/sjsone/bhaus-util/pkg/util"
)

type importSummary struct{ Written, Skipped int }

// runImportOutput is the single consumer for all languages and Git selections.
// A file is locally validated and atomically persisted before generation resumes.
// Completed files remain on disk if a later output or contextual check fails.
func runImportOutput(ctx context.Context, events iter.Seq2[importer.Event, error], outDir string, stdout, stderr io.Writer) (importSummary, error) {
	var summary importSummary
	root := outDir
	if root == "" {
		var err error
		root, err = os.MkdirTemp("", "bhaus-import-output-*")
		if err != nil {
			return summary, err
		}
		defer os.RemoveAll(root)
	}
	var targets []string
	seen := make(map[string]bool)
	contextFiles := make(map[string]bool)
	report := func(diagnostics []lint.Diagnostic) {
		for _, diagnostic := range diagnostics {
			path := util.URIToPath(diagnostic.URI)
			if outDir == "" {
				if rel, err := filepath.Rel(root, path); err == nil {
					path = rel
				}
			}
			fmt.Fprintf(stderr, "%s:%d:%d: %s: %s [%s]\n", path, diagnostic.Span.Start.Line+1, diagnostic.Span.Start.Column+1, diagnostic.Severity, diagnostic.Message, diagnostic.Rule)
		}
	}
	for event, err := range events {
		if err != nil {
			return summary, err
		}
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		kinds := 0
		if event.File != nil {
			kinds++
		}
		if event.Skipped != nil {
			kinds++
		}
		if event.ContextFile != nil {
			kinds++
		}
		if kinds != 1 {
			return summary, fmt.Errorf("importer event must contain exactly one file, skip or context file")
		}
		if event.Skipped != nil {
			fmt.Fprintf(stderr, "skipped %s: %s\n", event.Skipped.Path, event.Skipped.Reason)
			summary.Skipped++
			continue
		}
		file := event.File
		if file == nil {
			file = event.ContextFile
		}
		if file == nil {
			return summary, fmt.Errorf("importer yielded an empty event")
		}
		if !filepath.IsLocal(filepath.FromSlash(file.Path)) {
			return summary, fmt.Errorf("invalid output path %q", file.Path)
		}
		key := filepath.Clean(filepath.FromSlash(file.Path))
		path := filepath.Join(root, key)
		absolute, err := filepath.Abs(path)
		if err != nil {
			return summary, err
		}
		parsed, err := parser.Parse(util.PathToURI(absolute), file.Content)
		if err != nil {
			return summary, err
		}
		diagnostics := lint.CheckLocal(parsed)
		if event.ContextFile == nil || lint.HasError(diagnostics) {
			report(diagnostics)
		}
		if lint.HasError(diagnostics) {
			return summary, fmt.Errorf("%s: generated design failed local lint", file.Path)
		}
		if event.ContextFile != nil {
			if outDir != "" {
				return summary, fmt.Errorf("validation-only output is only supported for stdout")
			}
			if err := writeImportedFile(path, file.Content); err != nil {
				return summary, err
			}
			contextFiles[key] = true
			continue
		}
		for _, name := range file.Removed {
			fmt.Fprintf(stderr, "removed %s from %s\n", name, file.Path)
		}
		if seen[key] {
			return summary, fmt.Errorf("duplicate output path %q", file.Path)
		}
		seen[key] = true
		if outDir != "" || !contextFiles[key] {
			if err := writeImportedFile(path, file.Content); err != nil {
				return summary, err
			}
		}
		targets = append(targets, path)
		if outDir == "" {
			if _, err := fmt.Fprintf(stdout, "# ==== %s ====\n%s\n", file.Path, file.Content); err != nil {
				return summary, err
			}
		} else {
			fmt.Fprintf(stderr, "wrote %s\n", path)
		}
		summary.Written++
	}
	if err := ctx.Err(); err != nil {
		return summary, err
	}
	if len(targets) > 0 {
		fmt.Fprintln(stderr, "checking cross-file references...")
		files, uris, err := lint.LoadPaths(targets...)
		if err != nil {
			return summary, err
		}
		diagnostics := lint.CheckContextFiles(files, uris)
		report(diagnostics)
		if lint.HasError(diagnostics) {
			return summary, fmt.Errorf("imported designs failed cross-file lint")
		}
	}
	if err := ctx.Err(); err != nil {
		return summary, err
	}
	return summary, nil
}

// A temporary sibling keeps an interrupted write from truncating the old design.
func writeImportedFile(destination, content string) error {
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return err
	}
	mode := os.FileMode(0644)
	if info, err := os.Lstat(destination); err == nil && info.Mode().IsRegular() {
		mode = info.Mode().Perm()
	}
	temporary, err := os.CreateTemp(filepath.Dir(destination), ".bhaus-import-*")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	defer temporary.Close()
	if _, err := io.WriteString(temporary, content); err != nil {
		return err
	}
	if err := temporary.Chmod(mode); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), destination)
}
