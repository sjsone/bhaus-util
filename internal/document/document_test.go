package document

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

const source = `VERSION 0.4
INCLUDE dependency.bhaus
# Repository docs
CLASS Domain/Repository:
    PUBLIC name: String
    PUBLIC find(id: Integer): ?User
        # Existing behavior
        > return a user
    PRIVATE find(name: String): ?User

FUNCTION lookup(): ?User
`

func newDocument(t *testing.T) *Document {
	t.Helper()
	doc, err := Parse("test.bhaus", source)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func publicMethod(doc *Document) *ast.MethodMember {
	return doc.File().Decls[2].(*ast.ClassDecl).Members[1].(*ast.MethodMember)
}

func TestEditAndSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "design.bhaus")
	dependency := filepath.Join(dir, "dependency.bhaus")
	if err := os.WriteFile(path, []byte(source), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dependency, []byte("EXTERN User\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	method := publicMethod(doc)
	if err := doc.SetIntents(method, " return the user with the given id "); err != nil {
		t.Fatal(err)
	}
	if err := doc.AppendIntents(method, "return null when no user matches"); err != nil {
		t.Fatal(err)
	}
	function := doc.File().Decls[3].(*ast.FunctionDecl)
	if err := doc.SetIntents(function, "return the current user"); err != nil {
		t.Fatal(err)
	}
	if err := doc.Save(path); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		"# Repository docs\nCLASS Domain/Repository:",
		"    PUBLIC find(id: Integer): ?User\n        # Existing behavior\n        > return the user with the given id\n        > return null when no user matches\n",
		"    PRIVATE find(name: String): ?User\n",
		"FUNCTION lookup(): ?User\n    > return the current user\n",
	} {
		if !strings.Contains(string(content), text) {
			t.Errorf("missing %q in:\n%s", text, content)
		}
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("permissions changed to %o", info.Mode().Perm())
	}
	dep, _ := os.ReadFile(dependency)
	if string(dep) != "EXTERN User\n" {
		t.Fatal("included document was changed")
	}
	updated := publicMethod(doc)
	if updated == method || updated.Intents[1].Pos().Offset == 0 {
		t.Fatal("save did not refresh the AST and source spans")
	}
	if err := doc.SetIntents(method, "stale"); err == nil {
		t.Fatal("stale node accepted")
	}
	if err := doc.Save(path); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(path)
	if string(content) != string(again) {
		t.Fatalf("repeated save changed output:\n%s", again)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("temporary files left behind: %v", entries)
	}
}

func TestRejectInvalidIntentChanges(t *testing.T) {
	doc := newDocument(t)
	method := publicMethod(doc)
	other := newDocument(t)
	var nilMethod *ast.MethodMember
	for name, run := range map[string]func() error{
		"blank":        func() error { return doc.SetIntents(method, "good", " ") },
		"newline":      func() error { return doc.SetIntents(method, "good\nCLASS Injected:") },
		"CRLF":         func() error { return doc.AppendIntents(method, "good\r\nCLASS Injected:") },
		"invalid UTF8": func() error { return doc.SetIntents(method, string([]byte{0xff})) },
		"foreign":      func() error { return doc.SetIntents(publicMethod(other), "do work") },
		"property":     func() error { return doc.SetIntents(doc.File().Decls[2].(*ast.ClassDecl).Members[0], "do work") },
		"nil":          func() error { return doc.SetIntents(nil, "do work") },
		"typed nil":    func() error { return doc.AppendIntents(nilMethod, "do work") },
	} {
		t.Run(name, func(t *testing.T) {
			before, err := doc.Bytes()
			if err != nil {
				t.Fatal(err)
			}
			if err := run(); err == nil {
				t.Fatal("expected an error")
			}
			after, err := doc.Bytes()
			if err != nil || string(before) != string(after) {
				t.Fatalf("failed request mutated document: %v", err)
			}
		})
	}
}

func TestClearIntentsRetainsComments(t *testing.T) {
	doc := newDocument(t)
	method := publicMethod(doc)
	if err := doc.SetIntents(method); err != nil {
		t.Fatal(err)
	}
	content, err := doc.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "> return a user") || !strings.Contains(string(content), "# Existing behavior") {
		t.Fatalf("unexpected output:\n%s", content)
	}
	if _, err := Parse("test.bhaus", string(content)); err != nil {
		t.Fatal(err)
	}
}

func TestNumberedIntentEditsPreserveAnchors(t *testing.T) {
	doc := newDocument(t)
	method := publicMethod(doc)
	if err := doc.AppendIntents(method, "return null when absent", "record the lookup"); err != nil {
		t.Fatal(err)
	}
	first := method.Intents[0].Base
	last := method.Intents[2]
	if err := doc.ReplaceIntent(method, 0, " return the active user "); err != nil {
		t.Fatal(err)
	}
	if method.Intents[0].Base != first || method.Intents[0].Text != "return the active user" {
		t.Fatal("replacement lost the original anchor or failed to normalize text")
	}
	if err := doc.RemoveIntent(method, 1); err != nil {
		t.Fatal(err)
	}
	if len(method.Intents) != 2 || method.Intents[1] != last {
		t.Fatal("removal changed a remaining intent's identity")
	}
	foreign := publicMethod(newDocument(t))
	for _, edit := range []func() error{
		func() error { return doc.ReplaceIntent(method, 0, "bad\ntext") },
		func() error { return doc.ReplaceIntent(method, -1, "do work") },
		func() error { return doc.ReplaceIntent(method, 2, "do work") },
		func() error { return doc.ReplaceIntent(foreign, 0, "do work") },
		func() error { return doc.RemoveIntent(method, -1) },
		func() error { return doc.RemoveIntent(method, 2) },
		func() error { return doc.RemoveIntent(foreign, 0) },
	} {
		before, err := doc.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if err := edit(); err == nil {
			t.Fatal("invalid numbered edit succeeded")
		}
		after, err := doc.Bytes()
		if err != nil || string(before) != string(after) {
			t.Fatalf("failed numbered edit changed the document: %v", err)
		}
	}
}

func TestInvalidSaveDoesNotReplaceFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "design.bhaus")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	doc := newDocument(t)
	publicMethod(doc).Intents = []*ast.FunctionalIntent{{Text: "bad\nCLASS Injected:"}}
	if err := doc.Save(path); err == nil {
		t.Fatal("expected save error")
	}
	content, _ := os.ReadFile(path)
	if string(content) != source {
		t.Fatal("failed save changed the existing file")
	}
}

func TestSaveRejectsSymlink(t *testing.T) {
	doc := newDocument(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "target.bhaus")
	link := filepath.Join(dir, "link.bhaus")
	if err := os.WriteFile(target, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := doc.Save(link); err == nil {
		t.Fatal("save over symlink succeeded")
	}
	content, _ := os.ReadFile(target)
	if string(content) != source {
		t.Fatal("symlink target was changed")
	}
}

func TestSaveNewFileAndFailure(t *testing.T) {
	doc := newDocument(t)
	dir := t.TempDir()
	if err := doc.Save(filepath.Join(dir, "new.bhaus")); err != nil {
		t.Fatal(err)
	}
	if err := doc.Save(filepath.Join(dir, "missing", "new.bhaus")); err == nil {
		t.Fatal("save to nonexistent directory succeeded")
	}
	if err := doc.Save(dir); err == nil {
		t.Fatal("save over directory succeeded")
	}
	if _, err := Parse("bad.bhaus", "CLASS Broken:\nPUBLIC"); err == nil {
		t.Fatal("accepted a syntax error")
	}
}
