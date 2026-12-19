package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/scaffold"
)

func TestScaffoldSyntaxErrorsProduceNoOutput(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(map[bool]string{false: "stdout", true: "files"}[write], func(t *testing.T) {
			dir := t.TempDir()
			good := filepath.Join(dir, "good.bhaus")
			bad := filepath.Join(dir, "bad.bhaus")
			for path, source := range map[string]string{
				good: "VERSION 0.4\nSTRUCT Good:\n    PUBLIC id: Integer\n",
				bad:  "VERSION 0.4\n@@@\n",
			} {
				if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			outDir := filepath.Join(dir, "out")
			if err := os.Mkdir(outDir, 0o755); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(outDir, "existing.go")
			if err := os.WriteFile(sentinel, []byte("existing content"), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"go", "--template-dir", filepath.Join(dir, "templates"), "--name", "Good"}
			if write {
				args = append(args, "--out-dir", outDir)
			}
			// Validate every input even when --name selects a valid declaration from an earlier file.
			args = append(args, good, bad)
			code := -1
			var stderr string
			stdout := captureStdout(t, func() {
				stderr = captureStderr(t, func() { code = handleScaffold(args) })
			})
			if code != 1 || stdout != "" || !strings.Contains(stderr, bad+":2:1: error:") || !strings.Contains(stderr, "[syntax]") {
				t.Fatalf("exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
			}
			entries, err := os.ReadDir(outDir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("failed scaffold wrote output files: %v, %v", entries, err)
			}
			content, err := os.ReadFile(sentinel)
			if err != nil || string(content) != "existing content" {
				t.Fatalf("existing file changed: %q, %v", content, err)
			}
		})
	}
}

func TestScaffoldValidSyntaxAllowsUnresolvedTypes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "model.bhaus")
	if err := os.WriteFile(path, []byte("VERSION 0.4\nSTRUCT Model:\n    PUBLIC user: Missing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code := -1
	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() {
			code = handleScaffold([]string{"go", "--template-dir", filepath.Join(dir, "templates"), path})
		})
	})
	if code != 0 || stderr != "" || !strings.Contains(stdout, "type Model struct") {
		t.Fatalf("exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
	}
}

func TestScaffoldTypeScriptKeepsNamespacedFiles(t *testing.T) {
	dir := t.TempDir()
	model := filepath.Join(dir, "model.bhaus")
	if err := os.WriteFile(model, []byte("VERSION 0.4\nSTRUCT A/User:\n    PUBLIC name: String\nSTRUCT B/User:\n    PUBLIC id: Integer\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(dir, "out")
	code := -1
	stderr := captureStderr(t, func() {
		code = handleScaffold([]string{"typescript", "--template-dir", filepath.Join(dir, "templates"), "--out-dir", outDir, model})
	})
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for path, want := range map[string]string{"A/User.ts": "name: string;", "B/User.ts": "id: number;"} {
		content, err := os.ReadFile(filepath.Join(outDir, filepath.FromSlash(path)))
		if err != nil || !strings.Contains(string(content), want) {
			t.Errorf("%s = %q, %v; want %q", path, content, err, want)
		}
	}
}

func TestScaffoldRejectsDuplicateOutputsBeforeEmitting(t *testing.T) {
	for _, write := range []bool{false, true} {
		t.Run(map[bool]string{false: "stdout", true: "files"}[write], func(t *testing.T) {
			dir := t.TempDir()
			model := filepath.Join(dir, "model.bhaus")
			if err := os.WriteFile(model, []byte("VERSION 0.4\nSTRUCT Good:\n    PUBLIC id: Integer\nSTRUCT User:\n    PUBLIC name: String\nCLASS User:\n    PUBLIC id: Integer\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			outDir := filepath.Join(dir, "out")
			if err := os.Mkdir(outDir, 0o755); err != nil {
				t.Fatal(err)
			}
			sentinel := filepath.Join(outDir, "User.php")
			if err := os.WriteFile(sentinel, []byte("existing content"), 0o644); err != nil {
				t.Fatal(err)
			}
			args := []string{"php", "--template-dir", filepath.Join(dir, "templates")}
			if write {
				args = append(args, "--out-dir", outDir)
			}
			args = append(args, model)
			code := -1
			var stderr string
			stdout := captureStdout(t, func() {
				stderr = captureStderr(t, func() { code = handleScaffold(args) })
			})
			if code != 1 || stdout != "" || !strings.Contains(stderr, "collision") || !strings.Contains(stderr, "User.php") {
				t.Fatalf("exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
			}
			entries, err := os.ReadDir(outDir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("collision wrote files: %v, %v", entries, err)
			}
			content, err := os.ReadFile(sentinel)
			if err != nil || string(content) != "existing content" {
				t.Fatalf("collision changed existing file: %q, %v", content, err)
			}
		})
	}
}

func TestWriteFilesPreflightsPaths(t *testing.T) {
	for _, test := range []struct {
		name  string
		paths []string
	}{
		{"duplicate", []string{"User.ts", "User.ts"}},
		{"case", []string{"User.ts", "user.ts"}},
		{"normalized", []string{"A/User.ts", "A/./User.ts"}},
		{"file and directory", []string{"A.ts", "A.ts/User.ts"}},
		{"directory and file", []string{"A.ts/User.ts", "A.ts"}},
		{"outside output directory", []string{"../outside.ts"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "out")
			files := []scaffold.GeneratedFile{{Path: "Good.ts", Content: "keep output untouched"}}
			for _, path := range test.paths {
				files = append(files, scaffold.GeneratedFile{Path: path, Content: "generated"})
			}
			if err := writeFiles(outDir, files); err == nil {
				t.Fatal("expected output validation failure")
			}
			if _, err := os.Stat(outDir); !os.IsNotExist(err) {
				t.Fatalf("output directory was created: %v", err)
			}
		})
	}
}
