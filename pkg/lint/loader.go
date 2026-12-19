package lint

import (
	"os"
	"path/filepath"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/include"
	"github.com/sjsone/bhaus-util/pkg/parser"
	"github.com/sjsone/bhaus-util/pkg/util"
)

// Load reads and parses rootPath together with every file it pulls in through INCLUDE. It resolves each INCLUDE recursively, relative to that file's own directory. It returns the parsed fileset keyed by URI, plus the root file's URI. Pass both to Check.
//
// Load treats included files as best-effort. If it cannot read or parse an included file, it skips that file rather than failing the whole load, because only the root file gets linted. Load returns an error only when it cannot read or parse the root file itself.
func Load(rootPath string) (files map[string]*ast.File, rootURI string, err error) {
	abs, err := filepath.Abs(rootPath)
	if err != nil {
		return nil, "", err
	}
	rootURI = util.PathToURI(abs)

	files = make(map[string]*ast.File)
	if err := loadFile(abs, files); err != nil {
		return nil, "", err
	}
	return files, rootURI, nil
}

func loadFile(path string, files map[string]*ast.File) error {
	uri := util.PathToURI(path)
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	file, err := parser.Parse(uri, string(content))
	if err != nil {
		return err
	}
	files[uri] = file
	loadIncludes(uri, string(content), files)
	return nil
}

// loadIncludes recursively loads the files included by the document at uri. It stores each parsed file in files. It skips URIs already loaded and it skips includes it cannot read or parse.
func loadIncludes(uri, content string, files map[string]*ast.File) {
	for _, path := range include.Match(uri, content) {
		matchURI := util.PathToURI(path)
		if _, ok := files[matchURI]; ok {
			continue
		}
		_ = loadFile(path, files)
	}
}
