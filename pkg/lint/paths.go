package lint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/util"
)

// LoadPaths discovers lint targets in files and directories and loads their INCLUDE dependencies. Directories are searched recursively, skipping hidden directories, vendor, node_modules and symlinks. Explicit files and directories are always considered, even in skipped trees. With no paths, it searches the current directory.
//
// The returned targets are unique, absolute file URIs in lexical order. Included files outside the selected paths supply context without becoming targets. Failure to discover or load a target is an error; INCLUDE loading retains Load's best-effort behavior. An empty selection is an error.
func LoadPaths(paths ...string) (files map[string]*ast.File, targets []string, err error) {
	if len(paths) == 0 {
		paths = []string{"."}
	}
	selected := make(map[string]bool)
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, nil, err
		}
		info, err := os.Stat(absolute)
		if err != nil {
			return nil, nil, err
		}
		if !info.IsDir() {
			selected[absolute] = true
			continue
		}
		// WalkDir does not follow a symlink used as its root either. Resolve explicitly named directory links while keeping discovered links skipped.
		root, err := os.Lstat(absolute)
		if err != nil {
			return nil, nil, err
		}
		if root.Mode()&os.ModeSymlink != 0 {
			absolute, err = filepath.EvalSymlinks(absolute)
			if err != nil {
				return nil, nil, err
			}
		}
		err = filepath.WalkDir(absolute, func(current string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				name := entry.Name()
				if current != absolute && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules") {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.Type().IsRegular() && filepath.Ext(entry.Name()) == ".bhaus" {
				selected[current] = true
			}
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	if len(selected) == 0 {
		return nil, nil, fmt.Errorf("no .bhaus files found in selected paths")
	}
	for path := range selected {
		targets = append(targets, util.PathToURI(path))
	}
	sort.Strings(targets)
	files = make(map[string]*ast.File)
	for _, uri := range targets {
		if _, ok := files[uri]; ok {
			continue
		}
		if err := loadFile(util.URIToPath(uri), files); err != nil {
			return nil, nil, err
		}
	}
	return files, targets, nil
}
