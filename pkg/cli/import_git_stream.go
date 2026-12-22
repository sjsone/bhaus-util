package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"sort"

	"github.com/sjsone/bhaus-util/pkg/importer"
)

// Snapshot contents live on disk while Git selection keeps only output paths
// and selected declaration names in memory. Temporary files never reach out-dir.
type importSnapshot struct {
	files   map[string]string
	skipped []importer.SkippedFile
}

func spoolImportSnapshot(ctx context.Context, imp importer.Importer, sources []importer.SourceFile, directory string) (*importSnapshot, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	snapshot := &importSnapshot{files: make(map[string]string)}
	for event, err := range imp.Stream(ctx, sources, importer.Options{}) {
		if err != nil {
			return nil, err
		}
		if event.Skipped != nil {
			snapshot.skipped = append(snapshot.skipped, *event.Skipped)
			continue
		}
		if event.File == nil {
			return nil, fmt.Errorf("expected generated file in Git snapshot")
		}
		if _, ok := snapshot.files[event.File.Path]; ok {
			return nil, fmt.Errorf("duplicate output path %q", event.File.Path)
		}
		path := filepath.Join(directory, fmt.Sprintf("%d.json", len(snapshot.files)))
		file, err := os.Create(path)
		if err != nil {
			return nil, err
		}
		err = json.NewEncoder(file).Encode(event.File)
		closeErr := file.Close()
		if err != nil {
			return nil, err
		}
		if closeErr != nil {
			return nil, closeErr
		}
		snapshot.files[event.File.Path] = path
	}
	return snapshot, nil
}

func (s *importSnapshot) read(path string) (*importer.GeneratedFile, error) {
	diskPath, ok := s.files[path]
	if !ok {
		return nil, nil
	}
	file, err := os.Open(diskPath)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var output importer.GeneratedFile
	if err := json.NewDecoder(file).Decode(&output); err != nil {
		return nil, err
	}
	return &output, nil
}

func streamGitImport(ctx context.Context, imp importer.Importer, previous, sources []importer.SourceFile, options importer.Options, outDir string) iter.Seq2[importer.Event, error] {
	return func(yield func(importer.Event, error) bool) {
		directory, err := os.MkdirTemp("", "bhaus-import-git-*")
		if err != nil {
			yield(importer.Event{}, err)
			return
		}
		defer os.RemoveAll(directory)
		before, err := spoolImportSnapshot(ctx, imp, previous, filepath.Join(directory, "before"))
		if err != nil {
			yield(importer.Event{}, fmt.Errorf("importing Git baseline: %w", err))
			return
		}
		after, err := spoolImportSnapshot(ctx, imp, sources, filepath.Join(directory, "after"))
		if err != nil {
			yield(importer.Event{}, err)
			return
		}
		paths := make(map[string]bool)
		for path := range before.files {
			paths[path] = true
		}
		for path := range after.files {
			paths[path] = true
		}
		selection := make(map[string]map[string]bool)
		ordered := make([]string, 0, len(paths))
		for path := range paths {
			ordered = append(ordered, path)
		}
		sort.Strings(ordered)
		for _, path := range ordered {
			if err := ctx.Err(); err != nil {
				yield(importer.Event{}, err)
				return
			}
			old, err := before.read(path)
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			next, err := after.read(path)
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			changed, err := changedImportDeclarations(old, next)
			if err != nil {
				yield(importer.Event{}, fmt.Errorf("%s: %w", path, err))
				return
			}
			if len(changed) > 0 {
				selection[path] = changed
			}
		}
		if len(selection) == 0 {
			for _, skipped := range after.skipped {
				if !yield(importer.Event{Skipped: &skipped}, nil) {
					return
				}
			}
			return
		}
		options.DeclarationSelection = selection
		for event, err := range imp.Stream(ctx, sources, options) {
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			if event.Skipped != nil {
				if !yield(event, nil) {
					return
				}
				continue
			}
			if event.File == nil {
				yield(importer.Event{}, fmt.Errorf("expected generated file"))
				return
			}
			path := event.File.Path
			// Stdout remains a selection of declarations. Full outputs are staged only
			// for lint context, including unchanged declarations and INCLUDE targets.
			if outDir == "" {
				if !yield(importer.Event{ContextFile: event.File}, nil) {
					return
				}
			}
			if len(selection[path]) == 0 {
				continue
			}
			old, err := before.read(path)
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			merged, err := mergeImportedFile(old, event.File, outDir, selection[path])
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			if merged != nil {
				if !yield(importer.Event{File: merged}, nil) {
					return
				}
			}
		}
		// Deleted or newly skipped outputs do not appear in the generation stream.
		for _, path := range ordered {
			if _, ok := after.files[path]; ok || len(selection[path]) == 0 {
				continue
			}
			old, err := before.read(path)
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			merged, err := mergeImportedFile(old, nil, outDir, selection[path])
			if err != nil {
				yield(importer.Event{}, err)
				return
			}
			if merged != nil {
				if !yield(importer.Event{File: merged}, nil) {
					return
				}
			}
		}
	}
}
