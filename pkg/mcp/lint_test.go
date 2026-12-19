package mcp

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
)

func TestLintConfinedIncludesAndCycles(t *testing.T) {
	server, root := fixture(t)
	writeFixture(t, root, "design/root.bhaus", "VERSION 0.4\nINCLUDE ../shared/*\nCLASS Repository:\n    PUBLIC find(): User\n")
	writeFixture(t, root, "shared/user.bhaus", "VERSION 0.4\nINCLUDE ../design/root.bhaus\nSTRUCT User:\n    PUBLIC id: Integer\n")
	got := result[tools.LintResult](t, server.tools.Lint(tools.DesignRequest{Path: "design/root.bhaus"}))
	if !got.ContextComplete || len(got.Diagnostics) != 0 || len(got.IncludeIssues) != 0 {
		t.Fatalf("unexpected lint: %+v", got)
	}
	if !reflect.DeepEqual(got.LoadedFiles, []string{"design/root.bhaus", "shared/user.bhaus"}) {
		t.Fatalf("unexpected loaded files: %v", got.LoadedFiles)
	}
}

func TestLintReportsIncompleteIncludes(t *testing.T) {
	for _, tc := range []struct{ name, pattern, reason string }{
		{"unmatched", "missing/*.bhaus", "unmatched"},
		{"outside", "../outside.bhaus", "outside_workspace"},
		{"bad syntax", "bad.bhaus", "invalid_syntax"},
		{"directory", "directory.bhaus", "unreadable"},
		{"external symlink", "external.bhaus", "outside_workspace"},
		{"external directory glob", "external/*.bhaus", "outside_workspace"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, root := fixture(t)
			writeFixture(t, root, "root.bhaus", "VERSION 0.4\nINCLUDE "+tc.pattern+"\nSTRUCT Local:\n")
			writeFixture(t, root, "bad.bhaus", "CLASS Broken:\nPUBLIC\n")
			if err := os.Mkdir(filepath.Join(root, "directory.bhaus"), 0o755); err != nil {
				t.Fatal(err)
			}
			outside := t.TempDir()
			writeFixture(t, outside, "secret.bhaus", "VERSION 0.4\nSTRUCT Secret:\n")
			if err := os.Symlink(filepath.Join(outside, "secret.bhaus"), filepath.Join(root, "external.bhaus")); err != nil {
				t.Skip(err)
			}
			if err := os.Symlink(outside, filepath.Join(root, "external")); err != nil {
				t.Skip(err)
			}
			got := result[tools.LintResult](t, server.tools.Lint(tools.DesignRequest{Path: "root.bhaus"}))
			if got.ContextComplete || len(got.IncludeIssues) != 1 || got.IncludeIssues[0].Reason != tc.reason {
				t.Fatalf("unexpected context: %+v", got)
			}
			if len(got.LoadedFiles) != 1 {
				t.Fatalf("outside or invalid include was loaded: %+v", got)
			}
			if tc.reason == "unmatched" && (len(got.Diagnostics) != 1 || got.Diagnostics[0].Rule != "unmatched-include") {
				t.Fatalf("missing shared lint diagnostic: %+v", got)
			}
		})
	}
}

func TestLintReturnsSyntaxDiagnosticsAndIgnoresIncludedWarnings(t *testing.T) {
	server, root := fixture(t)
	writeFixture(t, root, "bad.bhaus", "VERSION 0.4\nCLASS Broken:\nPUBLIC\n")
	got := result[tools.LintResult](t, server.tools.Lint(tools.DesignRequest{Path: "bad.bhaus"}))
	found := false
	for _, diag := range got.Diagnostics {
		if diag.Rule == "syntax" {
			found = true
		}
		if diag.Location.Path != "bad.bhaus" || diag.Location.Line < 1 || diag.Location.Column < 1 {
			t.Fatalf("invalid location: %+v", diag)
		}
	}
	if !found {
		t.Fatal("syntax errors not returned as diagnostics")
	}
	expectFailure(t, server.tools.ListTargets(tools.ListTargetsRequest{Path: "bad.bhaus"}), "syntax_error")
	writeFixture(t, root, "context.bhaus", "VERSION 0.4\nSTRUCT Context:\n    PUBLIC missing: Missing\n")
	writeFixture(t, root, "root.bhaus", "VERSION 0.4\nINCLUDE context.bhaus\nSTRUCT Root:\n")
	clean := result[tools.LintResult](t, server.tools.Lint(tools.DesignRequest{Path: "root.bhaus"}))
	if !clean.ContextComplete || len(clean.Diagnostics) != 0 {
		t.Fatalf("included document was itself linted: %+v", clean)
	}
}
