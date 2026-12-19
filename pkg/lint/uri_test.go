package lint

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/util"
)

func TestLoadEncodedPathsAndIncludes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b%#ü")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	root, dep := filepath.Join(dir, "root.bhaus"), filepath.Join(dir, "dep.bhaus")
	for path, source := range map[string]string{
		root: "VERSION 0.4\nINCLUDE dep.bhaus\nSTRUCT Root:\n    PUBLIC dependency: Dependency\n",
		dep:  "VERSION 0.4\nEXTERN Dependency\n",
	} {
		if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, uri, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if uri != util.PathToURI(root) || len(files) != 2 || files[util.PathToURI(dep)] == nil {
		t.Fatalf("unexpected URI or files: %q, %v", uri, files)
	}
	if diags := Check(files, uri); len(diags) != 0 {
		t.Fatalf("encoded INCLUDE diagnostics: %+v", diags)
	}
	loaded, targets, err := LoadPaths(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(targets, []string{uri}) || len(loaded) != 2 {
		t.Fatalf("unexpected targets or dependencies: %v, %v", targets, loaded)
	}
	if diags := CheckFiles(loaded, targets); len(diags) != 0 {
		t.Fatalf("encoded path lint diagnostics: %+v", diags)
	}
}
