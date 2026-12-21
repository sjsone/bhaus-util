package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/importer"
)

type importGitOptions struct {
	requested bool
	lastSet   bool
	staged    bool
	last      int
	from, to  string
}

func (o importGitOptions) enabled() bool {
	return o.requested || o.staged || o.last != 0 || o.from != "" || o.to != ""
}

func (o importGitOptions) validate() error {
	if o.last < 0 || (o.lastSet && o.last == 0) {
		return fmt.Errorf("--git-last must be positive")
	}
	selectors := 0
	if o.staged {
		selectors++
	}
	if o.last != 0 {
		selectors++
	}
	if o.from != "" {
		selectors++
	}
	if selectors != 1 || (o.to != "" && o.from == "") {
		return fmt.Errorf("choose exactly one of --git-staged, --git-last N, or --git-from REV [--git-to REV]")
	}
	return nil
}

func importGitCommand(repo string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	data, err := cmd.Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, err
	}
	return data, nil
}

// collectGitImportSources reads both snapshots directly from Git. Source paths
// keep the same stable base as ordinary imports, never the changed-file subset.
func collectGitImportSources(paths, extensions []string, options importGitOptions) ([]importer.SourceFile, []importer.SourceFile, error) {
	if err := options.validate(); err != nil {
		return nil, nil, err
	}
	var absolute []string
	for _, path := range paths {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, nil, err
		}
		absolute = append(absolute, abs)
	}
	anchor := absolute[0]
	for {
		info, err := os.Stat(anchor)
		if err == nil && info.IsDir() {
			break
		}
		parent := filepath.Dir(anchor)
		if parent == anchor {
			return nil, nil, fmt.Errorf("cannot locate Git repository for %s", paths[0])
		}
		anchor = parent
	}
	root, err := importGitCommand(anchor, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, nil, err
	}
	repo := strings.TrimSpace(string(root))
	// Canonicalize the repository and scope paths consistently on systems where
	// temporary directories have symlinked parents (for example /var on macOS).
	if canonical, e := filepath.EvalSymlinks(repo); e == nil {
		repo = canonical
	}
	for i, path := range absolute {
		parent := path
		var tail []string
		for {
			canonical, e := filepath.EvalSymlinks(parent)
			if e == nil {
				absolute[i] = filepath.Join(append([]string{canonical}, tail...)...)
				break
			}
			next := filepath.Dir(parent)
			if next == parent {
				break
			}
			tail = append([]string{filepath.Base(parent)}, tail...)
			parent = next
		}
		relative, e := filepath.Rel(repo, absolute[i])
		if e != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return nil, nil, fmt.Errorf("source paths must belong to one Git repository")
		}
	}
	resolve := func(ref string) (string, error) {
		data, e := importGitCommand(repo, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
		return strings.TrimSpace(string(data)), e
	}
	before, after := "", ":"
	if options.staged {
		unmerged, e := importGitCommand(repo, "ls-files", "--unmerged", "-z")
		if e != nil {
			return nil, nil, e
		}
		if len(unmerged) > 0 {
			return nil, nil, fmt.Errorf("cannot import an index with unresolved conflicts")
		}
		// An unborn branch has an empty baseline.
		before, err = resolve("HEAD")
		if err != nil {
			if _, e := importGitCommand(repo, "symbolic-ref", "-q", "HEAD"); e != nil {
				return nil, nil, err
			}
			before = ""
		}
	} else {
		target := options.to
		if target == "" {
			target = "HEAD"
		}
		after, err = resolve(target)
		if err != nil {
			return nil, nil, err
		}
		base := options.from
		if options.last > 0 {
			base = "HEAD~" + strconv.Itoa(options.last)
		}
		before, err = resolve(base)
		if err != nil {
			return nil, nil, err
		}
	}
	list := func(revision string) ([]string, error) {
		if revision == "" {
			return nil, nil
		}
		var data []byte
		var e error
		if revision == ":" {
			data, e = importGitCommand(repo, "ls-files", "--cached", "--full-name", "-z")
		} else {
			data, e = importGitCommand(repo, "ls-tree", "-r", "--name-only", "-z", revision)
		}
		if e != nil {
			return nil, e
		}
		return strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"), nil
	}
	oldNames, err := list(before)
	if err != nil {
		return nil, nil, err
	}
	newNames, err := list(after)
	if err != nil {
		return nil, nil, err
	}
	allNames := make(map[string]bool)
	for _, name := range append(append([]string{}, oldNames...), newNames...) {
		allNames[name] = true
	}
	var bases []string
	for _, path := range absolute {
		relative, _ := filepath.Rel(repo, path)
		if allNames[filepath.ToSlash(relative)] {
			bases = append(bases, filepath.Dir(path))
		} else {
			bases = append(bases, path)
		}
	}
	base := commonDirectory(bases)
	accepted := make(map[string]bool)
	for _, ext := range extensions {
		accepted[strings.ToLower(ext)] = true
	}
	load := func(revision string, names []string) ([]importer.SourceFile, error) {
		var sources []importer.SourceFile
		seen := make(map[string]bool)
		for _, name := range names {
			if name == "" || seen[name] || !accepted[strings.ToLower(filepath.Ext(name))] {
				continue
			}
			seen[name] = true
			absoluteName := filepath.Join(repo, filepath.FromSlash(name))
			inScope := false
			for _, scope := range absolute {
				rel, e := filepath.Rel(scope, absoluteName)
				if e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					inScope = true
					break
				}
			}
			if !inScope {
				continue
			}
			relative, _ := filepath.Rel(base, absoluteName)
			ignored := false
			parts := strings.Split(filepath.ToSlash(relative), "/")
			for _, part := range parts[:len(parts)-1] {
				if strings.HasPrefix(part, ".") || part == "vendor" || part == "testdata" {
					ignored = true
				}
			}
			if ignored {
				continue
			}
			object := revision + ":" + name
			if revision == ":" {
				object = ":" + name
			}
			// Read Git blobs directly; never follow source paths into the working tree.
			content, e := importGitCommand(repo, "show", object)
			if e != nil {
				return nil, e
			}
			sources = append(sources, importer.SourceFile{Path: filepath.ToSlash(relative), Content: string(content)})
		}
		return sources, nil
	}
	oldSources, err := load(before, oldNames)
	if err != nil {
		return nil, nil, err
	}
	newSources, err := load(after, newNames)
	return oldSources, newSources, err
}
