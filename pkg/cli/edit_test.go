package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/internal/document"
	"github.com/sjsone/bhaus-util/pkg/ast"
)

const editSource = `VERSION 0.4
INCLUDE dependency.bhaus
EXTERN User

# Repository docs
CLASS Domain/Repository:
    PUBLIC name: String
    PUBLIC findById(id: Integer): ?User
        # Lookup behavior
        > return the user with the given id
        # Failure behavior
        > return null when no user matches

CLASS Other/Repository:
    PUBLIC findById(id: Integer): ?User
        > leave this method unchanged

PROTOCOL Domain/Readable:
    PUBLIC read(): String

FUNCTION Domain/lookup(): ?User
    > return the current user
`

func runEdit(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	code := -1
	var stderr string
	stdout := captureStdout(t, func() {
		stderr = captureStderr(t, func() { code = Run(append([]string{"bhaus-util", "edit"}, args...)) })
	})
	return code, stdout, stderr
}

func editFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "model.bhaus")
	if err := os.WriteFile(path, []byte(editSource), 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

func intentValues(t *testing.T, doc *document.Document, target string) []string {
	t.Helper()
	node, err := doc.IntentTarget(target)
	if err != nil {
		t.Fatal(err)
	}
	var intents []*ast.FunctionalIntent
	switch n := node.(type) {
	case *ast.MethodMember:
		intents = n.Intents
	case *ast.FunctionDecl:
		intents = n.Intents
	}
	values := make([]string, len(intents))
	for i, intent := range intents {
		values[i] = intent.Text
	}
	return values
}

func TestEditIntentPreviewOperations(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"set", []string{"--set", "return the active user", "--set", "record access"}, []string{"return the active user", "record access"}},
		{"append", []string{"--append", "record access", "--append", "emit an event"}, []string{"return the user with the given id", "return null when no user matches", "record access", "emit an event"}},
		{"replace", []string{"--replace", "2", "--text", "return null when the user is inactive"}, []string{"return the user with the given id", "return null when the user is inactive"}},
		{"remove first", []string{"--remove", "1"}, []string{"return null when no user matches"}},
		{"remove last", []string{"--remove", "2"}, []string{"return the user with the given id"}},
		{"clear", []string{"--clear"}, []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := editFixture(t)
			args := append([]string{"intent", "--target", "Domain/Repository/findById"}, tc.args...)
			code, stdout, stderr := runEdit(t, append(args, path)...)
			if code != 0 || stderr != "" {
				t.Fatalf("exit %d; stderr: %s", code, stderr)
			}
			doc, err := document.Parse(path, stdout)
			if err != nil {
				t.Fatal(err)
			}
			if got := intentValues(t, doc, "Domain/Repository/findById"); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("intents = %q, want %q", got, tc.want)
			}
			original, _ := os.ReadFile(path)
			if string(original) != editSource {
				t.Fatal("preview changed the source file")
			}
			before, err := document.Parse(path, editSource)
			if err != nil {
				t.Fatal(err)
			}
			for _, edited := range []*document.Document{before, doc} {
				node, err := edited.IntentTarget("Domain/Repository/findById")
				if err != nil {
					t.Fatal(err)
				}
				node.(*ast.MethodMember).Intents = nil
			}
			a, _ := json.Marshal(before.File())
			b, _ := json.Marshal(doc.File())
			if string(a) != string(b) {
				t.Fatalf("non-target AST changed:\nbefore: %s\nafter: %s", a, b)
			}
		})
	}
}

func TestEditIntentWriteFunctionAndProtocol(t *testing.T) {
	for _, target := range []string{"Domain/lookup", "Domain/Readable/read"} {
		t.Run(target, func(t *testing.T) {
			path := editFixture(t)
			code, stdout, stderr := runEdit(t, "intent", "--target", target, "--set", "return the requested value", "--write", path)
			if code != 0 || stdout != "" || stderr != "" {
				t.Fatalf("exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
			}
			doc, err := document.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := intentValues(t, doc, target); !reflect.DeepEqual(got, []string{"return the requested value"}) {
				t.Fatalf("unexpected saved intents: %q", got)
			}
			info, _ := os.Stat(path)
			if info.Mode().Perm() != 0o640 {
				t.Fatalf("permissions changed to %o", info.Mode().Perm())
			}
		})
	}
}

func TestEditIntentFailuresDoNotWrite(t *testing.T) {
	for name, operation := range map[string][]string{
		"no operation":           {},
		"conflicting operations": {"--set", "do work", "--append", "record access"},
		"conflicting clear":      {"--clear", "--remove", "1"},
		"false clear":            {"--clear=false"},
		"empty intent":           {"--set", " "},
		"multiline intent":       {"--append", "do work\nCLASS Injected:"},
		"zero index":             {"--remove", "0"},
		"negative index":         {"--replace", "-1", "--text", "do work"},
		"out of range":           {"--remove", "3"},
		"replace out of range":   {"--replace", "3", "--text", "do work"},
		"missing text":           {"--replace", "1"},
		"text without replace":   {"--set", "do work", "--text", "unused"},
		"unknown flag":           {"--bogus"},
	} {
		t.Run(name, func(t *testing.T) {
			path := editFixture(t)
			args := append([]string{"intent", "--target", "Domain/Repository/findById", "--write"}, operation...)
			code, stdout, stderr := runEdit(t, append(args, path)...)
			if code != 1 || stdout != "" || stderr == "" {
				t.Fatalf("exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
			}
			content, _ := os.ReadFile(path)
			if string(content) != editSource {
				t.Fatal("failed operation changed the source file")
			}
		})
	}
}

func TestEditIntentTargetResolution(t *testing.T) {
	for _, target := range []string{"", "findById", "Domain/Repository/name", "Unknown/run", "Domain/remote"} {
		t.Run(target, func(t *testing.T) {
			path := editFixture(t)
			if err := os.WriteFile(filepath.Join(filepath.Dir(path), "dependency.bhaus"), []byte("FUNCTION Domain/remote()\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr := runEdit(t, "intent", "--target", target, "--clear", "--write", path)
			if code != 1 || stdout != "" || stderr == "" {
				t.Fatalf("exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
			}
			content, _ := os.ReadFile(path)
			if string(content) != editSource {
				t.Fatal("target resolution failure changed the file")
			}
		})
	}
	path := editFixture(t)
	if err := os.WriteFile(path, []byte(editSource+"\nFUNCTION Domain/lookup(name: String): ?User\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runEdit(t, "intent", "--target", "Domain/lookup", "--clear", "--write", path)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "ambiguous") {
		t.Fatalf("ambiguous target: exit %d; stdout: %s; stderr: %s", code, stdout, stderr)
	}
}

func TestEditCommandHelpAndArguments(t *testing.T) {
	code := -1
	stdout := captureStdout(t, func() { code = Run([]string{"bhaus-util", "help", "edit", "intent"}) })
	if code != 0 || !strings.Contains(stdout, "--replace") {
		t.Fatalf("nested help: exit %d; stdout: %s", code, stdout)
	}
	for _, args := range [][]string{{"--help"}, {"intent", "--help"}} {
		code, stdout, stderr := runEdit(t, args...)
		if code != 0 || !strings.Contains(stdout, "bhaus-util edit") || stderr != "" {
			t.Fatalf("help %q: exit %d; stdout: %s; stderr: %s", args, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{
		{}, {"unknown"}, {"intent"},
		{"intent", "--target", "Domain/lookup", "--clear", "one.bhaus", "two.bhaus"},
		{"intent", "one.bhaus", "--clear"},
		{"intent", "--target", "Domain/lookup", "--clear", "missing.bhaus"},
	} {
		code, stdout, stderr := runEdit(t, args...)
		if code != 1 || stdout != "" || stderr == "" {
			t.Fatalf("args %q: exit %d; stdout: %s; stderr: %s", args, code, stdout, stderr)
		}
	}
}
