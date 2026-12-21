package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func importTestGit(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=Import Test", "GIT_AUTHOR_EMAIL=import@example.invalid", "GIT_COMMITTER_NAME=Import Test", "GIT_COMMITTER_EMAIL=import@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
func importTestWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}
func importTestRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	importTestGit(t, repo, "init", "-q")
	return repo
}
func importTestRun(t *testing.T, args ...string) string {
	t.Helper()
	var code int
	stderr := captureStderr(t, func() { code = handleImport(args) })
	if code != 0 {
		t.Fatalf("import %v exited %d: %s", args, code, stderr)
	}
	return stderr
}
func importTestRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestGitImportStagedWholeClassAndPreservesUnrelated(t *testing.T) {
	repo := importTestRepo(t)
	source := filepath.Join(repo, "model.go")
	methods := filepath.Join(repo, "methods.go")
	out := t.TempDir()
	importTestWrite(t, source, "package model\ntype User struct { ID int }\ntype Other struct { Name string }\n")
	importTestWrite(t, methods, "package model\nfunc (u User) Save() { println(1) }\nfunc (u User) Load() { println(2) }\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	importTestRun(t, "go", "--out-dir", out, repo)
	design := filepath.Join(out, "model.bhaus")
	content := strings.Replace(importTestRead(t, design), "PUBLIC name: String", "PUBLIC name: String\n    # user-written design", 1)
	content = strings.Replace(content, "PUBLIC save()", "PUBLIC save()\n        > stale intent", 1)
	importTestWrite(t, design, content)
	importTestWrite(t, methods, "package model\nfunc (u User) Save() { println(3) }\nfunc (u User) Load() { println(2) }\n")
	importTestGit(t, repo, "add", "methods.go")
	// The working copy differs from the index, including its type signature.
	importTestWrite(t, methods, "package model\nfunc (u User) Save(value string) {}\n")
	importTestRun(t, "go", "--git-staged", "--out-dir", out, repo)
	result := importTestRead(t, design)
	for _, want := range []string{"PUBLIC save()", "PUBLIC load()", "PUBLIC id: Integer", "# user-written design"} {
		if !strings.Contains(result, want) {
			t.Fatalf("missing %q:\n%s", want, result)
		}
	}
	if strings.Contains(result, "stale intent") || strings.Contains(result, "value: String") {
		t.Fatal(result)
	}
}

func TestGitImportLastCommitsAndHistoricalTarget(t *testing.T) {
	repo := importTestRepo(t)
	source := filepath.Join(repo, "src", "value.go")
	out := t.TempDir()
	importTestWrite(t, source, "package value\nfunc Keep() {}\nfunc Change() {}\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	initial := importTestGit(t, repo, "rev-parse", "HEAD")
	importTestRun(t, "go", "--out-dir", out, filepath.Join(repo, "src"))
	design := filepath.Join(out, "value.bhaus")
	importTestWrite(t, design, strings.Replace(importTestRead(t, design), "FUNCTION Value/keep()", "FUNCTION Value/keep()\n    > preserve manual intent", 1))
	importTestWrite(t, source, "package value\nfunc Keep() {}\n// Intent: return the selected value\nfunc Change() int { return 7 }\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "change")
	target := importTestGit(t, repo, "rev-parse", "HEAD")
	importTestWrite(t, source, "package value\nfunc Keep() {}\nfunc Change() string { return \"later\" }\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "later")
	importTestRun(t, "go", "--git-from", initial, "--git-to", target, "--out-dir", out, filepath.Join(repo, "src"))
	content := importTestRead(t, design)
	if !strings.Contains(content, "preserve manual intent") || !strings.Contains(content, "change(): Integer") || strings.Contains(content, "change(): String") {
		t.Fatal(content)
	}
	importTestRun(t, "go", "--git-last", "1", "--out-dir", out, filepath.Join(repo, "src"))
	if content = importTestRead(t, design); !strings.Contains(content, "change(): String") {
		t.Fatal(content)
	}
}

func TestGitImportDeletedDeclarationAndRenamedFile(t *testing.T) {
	repo := importTestRepo(t)
	old := filepath.Join(repo, "Old.php")
	out := t.TempDir()
	importTestWrite(t, old, "<?php class Old { public int $id; }\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	importTestRun(t, "php", "--out-dir", out, repo)
	importTestGit(t, repo, "mv", "Old.php", "New.php")
	importTestWrite(t, filepath.Join(repo, "New.php"), "<?php class NewName { public string $name; }\n")
	importTestGit(t, repo, "add", ".")
	importTestRun(t, "php", "--git-staged", "--out-dir", out, repo)
	if content := importTestRead(t, filepath.Join(out, "old.bhaus")); strings.Contains(content, "CLASS Old") {
		t.Fatal(content)
	}
	if content := importTestRead(t, filepath.Join(out, "new.bhaus")); !strings.Contains(content, "CLASS NewName") {
		t.Fatal(content)
	}
}

func TestGitImportPHPAndSwiftBodyChanges(t *testing.T) {
	for _, tc := range []struct{ lang, name, before, after, changed, keep string }{
		{"php", "Types.php", "<?php class One { public function run() { echo 1; } public function keep() {} } class Two { public int $id; }", "<?php class One { public function run() { echo 2; } public function keep() {} } class Two { public int $id; }", "CLASS One:", "CLASS Two:"},
		{"swift", "Types.swift", "class One { func run() { print(1) }; func keep() {} }\nclass Two { var id: Int = 0 }", "class One { func run() { print(2) }; func keep() {} }\nclass Two { var id: Int = 0 }", "CLASS One:", "CLASS Two:"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			repo := importTestRepo(t)
			path := filepath.Join(repo, tc.name)
			out := t.TempDir()
			importTestWrite(t, path, tc.before)
			importTestGit(t, repo, "add", ".")
			importTestGit(t, repo, "commit", "-qm", "initial")
			importTestRun(t, tc.lang, "--out-dir", out, repo)
			design := filepath.Join(out, "types.bhaus")
			content := importTestRead(t, design)
			content = strings.Replace(content, tc.changed, tc.changed+"\n    # replace this whole class", 1)
			content = strings.Replace(content, tc.keep, tc.keep+"\n    # preserve this class", 1)
			importTestWrite(t, design, content)
			importTestWrite(t, path, tc.after)
			importTestGit(t, repo, "add", ".")
			importTestRun(t, tc.lang, "--git-staged", "--out-dir", out, repo)
			content = importTestRead(t, design)
			if strings.Contains(content, "replace this whole class") || !strings.Contains(content, "preserve this class") || !strings.Contains(content, "PUBLIC keep()") {
				t.Fatal(content)
			}
		})
	}
}

func TestGitImportEmptyIndexAndInvalidFlags(t *testing.T) {
	repo := importTestRepo(t)
	importTestWrite(t, filepath.Join(repo, "first.go"), "package first\ntype First struct { ID int }\n")
	importTestGit(t, repo, "add", ".")
	out := t.TempDir()
	importTestRun(t, "go", "--git-staged", "--out-dir", out, repo)
	importTestGit(t, repo, "commit", "-qm", "initial")
	if message := importTestRun(t, "go", "--git-staged", "--out-dir", out, repo); !strings.Contains(message, "nothing to import") {
		t.Fatal(message)
	}
	for _, args := range [][]string{{"--git-staged", "--git-last", "1"}, {"--git-last", "-1"}, {"--git-last", "0"}, {"--git-to", "HEAD"}, {"--git-from", "missing-revision"}} {
		var code int
		captureStderr(t, func() { code = handleImport(append(append([]string{"go"}, args...), repo)) })
		if code == 0 {
			t.Fatalf("accepted %v", args)
		}
	}
}

func TestGitImportStdoutSelectsCompleteFunction(t *testing.T) {
	repo := importTestRepo(t)
	path := filepath.Join(repo, "functions.go")
	importTestWrite(t, path, "package example\nfunc Changed() {}\nfunc Unrelated() {}\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	importTestWrite(t, path, "package example\n// Intent: return the complete value\nfunc Changed(arg string) string { return arg }\nfunc Unrelated() {}\n")
	importTestGit(t, repo, "add", ".")
	stdout := captureStdout(t, func() { importTestRun(t, "go", "--git-staged", repo) })
	if !strings.Contains(stdout, "FUNCTION Example/changed(arg: String): String") || !strings.Contains(stdout, "> return the complete value") || strings.Contains(stdout, "unrelated") {
		t.Fatal(stdout)
	}
}

func TestGitImportInferenceOnlySelectedDeclarations(t *testing.T) {
	for _, language := range []string{"go", "php"} {
		t.Run(language, func(t *testing.T) {
			repo := importTestRepo(t)
			name, source := "model.go", "package model\ntype User struct {}\nfunc (u User) Changed() { println(1) }\nfunc (u User) Sibling() { println(7) }\nfunc Unrelated() { println(9) }\n"
			if language == "php" {
				name = "Model.php"
				source = "<?php class User { public function changed() { echo 1; } public function sibling() { echo 7; } } function unrelated() { echo 9; }"
			}
			path := filepath.Join(repo, name)
			importTestWrite(t, path, source)
			importTestGit(t, repo, "add", ".")
			importTestGit(t, repo, "commit", "-qm", "initial")
			importTestWrite(t, path, strings.Replace(source, "1", "2", 1))
			importTestGit(t, repo, "add", ".")
			var mu sync.Mutex
			var bodies []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					Messages []struct {
						Content string `json:"content"`
					} `json:"messages"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Error(err)
					http.Error(w, "bad request", 400)
					return
				}
				if len(request.Messages) != 2 {
					t.Error("unexpected messages")
					http.Error(w, "bad request", 400)
					return
				}
				mu.Lock()
				bodies = append(bodies, request.Messages[1].Content)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"[\"return the value\"]"}}]}`))
			}))
			defer server.Close()
			importTestRun(t, language, "--git-staged", "--inference-model", "test-model", "--inference-base-url", server.URL, "--out-dir", t.TempDir(), repo)
			mu.Lock()
			defer mu.Unlock()
			if len(bodies) != 2 || strings.Contains(strings.Join(bodies, "\n"), "9") {
				t.Fatalf("unexpected inference bodies: %v", bodies)
			}
		})
	}
}

func TestGitImportNetRevertDoesNotWrite(t *testing.T) {
	repo := importTestRepo(t)
	path := filepath.Join(repo, "model.go")
	original := "package model\ntype User struct { ID int }\n"
	importTestWrite(t, path, original)
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	importTestWrite(t, path, strings.Replace(original, "int", "string", 1))
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "change")
	importTestWrite(t, path, original)
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "revert")
	if message := importTestRun(t, "go", "--git-last", "2", "--out-dir", t.TempDir(), repo); !strings.Contains(message, "nothing to import") {
		t.Fatal(message)
	}
}

func TestGitImportRejectsBrokenDesignBeforeWriting(t *testing.T) {
	repo := importTestRepo(t)
	path := filepath.Join(repo, "model.go")
	out := t.TempDir()
	importTestWrite(t, path, "package model\ntype User struct { ID int }\n")
	importTestGit(t, repo, "add", ".")
	importTestGit(t, repo, "commit", "-qm", "initial")
	importTestWrite(t, path, "package model\ntype User struct { Name string }\n")
	importTestGit(t, repo, "add", ".")
	design := filepath.Join(out, "model.bhaus")
	broken := "VERSION 0.4\nCLASS ??? broken\n"
	importTestWrite(t, design, broken)
	code := 0
	captureStderr(t, func() { code = handleImport([]string{"go", "--git-staged", "--out-dir", out, repo}) })
	if code == 0 {
		t.Fatal("accepted broken design")
	}
	if content := importTestRead(t, design); content != broken {
		t.Fatal("overwrote broken design")
	}
}
