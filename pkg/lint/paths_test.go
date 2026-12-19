package lint

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func projectFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, path, content)
	return path
}

func TestLoadPathsRecursiveSelection(t *testing.T) {
	dir := t.TempDir()
	a := projectFile(t, dir, "a.bhaus", "VERSION 0.4\nSTRUCT A:\n")
	b := projectFile(t, dir, "nested/b.bhaus", "VERSION 0.4\nSTRUCT B:\n")
	projectFile(t, dir, "notes.txt", "not a design")
	for _, skipped := range []string{".git", ".hidden", "vendor", "node_modules"} {
		projectFile(t, dir, skipped+"/bad.bhaus", "CLASS @@@\n")
	}
	files, targets, err := LoadPaths(dir, filepath.Join(dir, "nested"), a, b)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"file://" + a, "file://" + b}
	if !reflect.DeepEqual(targets, want) || len(files) != 2 {
		t.Fatalf("targets = %v, loaded %d files; want %v", targets, len(files), want)
	}
	if diags := CheckFiles(files, targets); len(diags) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diags)
	}
	// An explicitly selected hidden directory is still searched.
	files, targets, err = LoadPaths(filepath.Join(dir, ".hidden"))
	if err != nil || len(targets) != 1 || !HasError(CheckFiles(files, targets)) {
		t.Fatalf("explicit hidden directory: targets=%v, error=%v", targets, err)
	}
}

func TestProjectReferencesShareScope(t *testing.T) {
	dir := t.TempDir()
	a := projectFile(t, dir, "a.bhaus", "VERSION 0.4\nSTRUCT A:\n    PUBLIC b: B\n")
	projectFile(t, dir, "nested/b.bhaus", "VERSION 0.4\nSTRUCT B:\n    PUBLIC a: A\n")
	files, targets, err := LoadPaths(dir)
	if err != nil {
		t.Fatal(err)
	}
	if diags := CheckFiles(files, targets); len(diags) != 0 {
		t.Fatalf("project references did not resolve: %v", diags)
	}
	files, targets, err = LoadPaths(a)
	if err != nil {
		t.Fatal(err)
	}
	if got := rulesOf(CheckFiles(files, targets))["unresolved-ref"]; got != 1 {
		t.Fatalf("single file should retain its reference scope, got %d unresolved refs", got)
	}
}

func TestProjectIncludesAreContextUnlessSelected(t *testing.T) {
	dir := t.TempDir()
	main := projectFile(t, dir, "model/main.bhaus", "VERSION 0.4\nINCLUDE ../types.bhaus\nSTRUCT User:\n    PUBLIC account: Account\n")
	types := projectFile(t, dir, "types.bhaus", "VERSION 0.4\nINCLUDE model/main.bhaus\nSTRUCT Account:\n    PUBLIC id: Missing\n")
	for _, input := range []string{main, filepath.Dir(main)} {
		files, targets, err := LoadPaths(input)
		if err != nil {
			t.Fatal(err)
		}
		if len(files) != 2 || len(targets) != 1 {
			t.Fatalf("include cycle: loaded %d files, targets=%v", len(files), targets)
		}
		if diags := CheckFiles(files, targets); len(diags) != 0 {
			t.Fatalf("context-only include produced diagnostics: %v", diags)
		}
	}
	files, targets, err := LoadPaths(dir, main)
	if err != nil {
		t.Fatal(err)
	}
	diags := CheckFiles(files, targets)
	if len(diags) != 1 || diags[0].URI != "file://"+types || diags[0].Rule != "unresolved-ref" {
		t.Fatalf("selected include must be checked once: %v", diags)
	}
}

func TestProjectDiagnosticsAreStableAndTargetsUnique(t *testing.T) {
	dir := t.TempDir()
	a := projectFile(t, dir, "a.bhaus", "VERSION 0.4\nSTRUCT Shared:\n    PUBLIC a: MissingA\n")
	b := projectFile(t, dir, "b.bhaus", "VERSION 0.4\nSTRUCT Shared:\n    PUBLIC b: MissingB\n")
	projectFile(t, dir, "c.bhaus", "VERSION 0.4\nSTRUCT Shared:\n")
	files, targets, err := LoadPaths(b, dir, a)
	if err != nil {
		t.Fatal(err)
	}
	diags := CheckFiles(files, append(targets, targets...))
	if got := rulesOf(diags); got["duplicate-decl"] != 3 || got["unresolved-ref"] != 2 {
		t.Fatalf("unexpected diagnostic counts: %v (%v)", got, diags)
	}
	for i := 1; i < len(diags); i++ {
		prev, cur := diags[i-1], diags[i]
		if prev.URI > cur.URI || (prev.URI == cur.URI && prev.Span.Start.Line > cur.Span.Start.Line) {
			t.Fatalf("diagnostics out of order: %v", diags)
		}
	}
	for i := 0; i < 10; i++ {
		if got := CheckFiles(files, targets); !reflect.DeepEqual(got, diags) {
			t.Fatalf("unstable diagnostics:\n%v\n%v", diags, got)
		}
	}
}

func TestLoadPathsDefaultsAndFailures(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, _, err := LoadPaths(); err == nil {
		t.Fatal("empty project should fail")
	}
	projectFile(t, dir, "main.bhaus", "VERSION 0.4\nSTRUCT Main:\n")
	files, targets, err := LoadPaths()
	if err != nil || len(targets) != 1 || len(CheckFiles(files, targets)) != 0 {
		t.Fatalf("default selection: targets=%v, error=%v", targets, err)
	}
	if _, _, err := LoadPaths(dir, filepath.Join(dir, "missing.bhaus")); err == nil {
		t.Fatal("missing explicit path must fail even with valid files selected")
	}
	broken := projectFile(t, dir, "broken.bhaus", "VERSION 0.4\nCLASS @@@ bad!!!\n")
	files, targets, err = LoadPaths(dir, broken)
	if err != nil {
		t.Fatal(err)
	}
	if got := rulesOf(CheckFiles(files, targets))["syntax"]; got == 0 {
		t.Fatal("project must report syntax errors in selected files")
	}
}

func TestLoadPathsDoesNotFollowDiscoveredSymlinks(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	projectFile(t, dir, "main.bhaus", "VERSION 0.4\nSTRUCT Main:\n")
	bad := projectFile(t, outside, "bad.bhaus", "VERSION 0.4\nCLASS @@@ bad!!!\n")
	for link, target := range map[string]string{"directory": outside, "file.bhaus": bad, "loop": dir} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
	}
	files, targets, err := LoadPaths(dir)
	if err != nil || len(targets) != 1 || len(CheckFiles(files, targets)) != 0 {
		t.Fatalf("symlink traversal: targets=%v, error=%v", targets, err)
	}
	files, targets, err = LoadPaths(filepath.Join(dir, "file.bhaus"))
	if err != nil || !HasError(CheckFiles(files, targets)) {
		t.Fatalf("explicit file symlink: targets=%v, error=%v", targets, err)
	}
	files, targets, err = LoadPaths(filepath.Join(dir, "directory"))
	if err != nil || len(targets) != 1 || !HasError(CheckFiles(files, targets)) {
		t.Fatalf("explicit directory symlink: targets=%v, error=%v", targets, err)
	}
}
