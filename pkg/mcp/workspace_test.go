package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
)

func TestWorkspaceValidationAndConfinement(t *testing.T) {
	server, root := fixture(t)
	outside := t.TempDir()
	writeFixture(t, outside, "outside.bhaus", "VERSION 0.4\nFUNCTION secret()\n")
	if newServer("") != nil || newServer(filepath.Join(root, "missing")) != nil || newServer(filepath.Join(root, "model.bhaus")) != nil {
		t.Fatal("invalid workspace accepted")
	}
	for _, path := range []string{"", filepath.Join(root, "model.bhaus"), "../model.bhaus", "../" + filepath.Base(outside) + "/outside.bhaus"} {
		expectFailure(t, server.tools.ListTargets(tools.ListTargetsRequest{Path: path}), "invalid_path")
	}
	for _, link := range []struct {
		name, target string
		outside      bool
	}{
		{"relative.bhaus", "model.bhaus", false},
		{"absolute.bhaus", filepath.Join(server.workspace, "model.bhaus"), false},
		{"launch-path.bhaus", filepath.Join(root, "model.bhaus"), false},
		{"external.bhaus", filepath.Join(outside, "outside.bhaus"), true},
		{"external-directory", outside, true},
	} {
		if err := os.Symlink(link.target, filepath.Join(root, link.name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		path := link.name
		if link.name == "external-directory" {
			path += "/outside.bhaus"
		}
		value := server.tools.ListTargets(tools.ListTargetsRequest{Path: path})
		if link.outside {
			expectFailure(t, value, "invalid_path")
		} else {
			got := result[tools.TargetList](t, value)
			if got.Path != "model.bhaus" {
				t.Fatalf("alias not canonicalized: %+v", got)
			}
		}
	}
	// Editing an internal symlink updates its target without replacing the link.
	got := result[tools.IntentEditResult](t, server.tools.EditIntents(tools.IntentEditRequest{Path: "relative.bhaus", Target: "Domain/lookup", ExpectedRevision: revision([]byte(testDesign)), Operation: tools.IntentEdit{Clear: pointer(true)}}))
	if !got.Changed {
		t.Fatal("symlink target not edited")
	}
	info, _ := os.Lstat(filepath.Join(root, "relative.bhaus"))
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("edit replaced the symlink")
	}
}

func TestPinnedWorkspaceRejectsReplacedDirectory(t *testing.T) {
	server, root := fixture(t)
	outside := t.TempDir()
	writeFixture(t, root, "nested/design.bhaus", "VERSION 0.4\nFUNCTION local()\n")
	writeFixture(t, outside, "design.bhaus", "VERSION 0.4\nFUNCTION secret()\n")
	name, problem := server.fs.resolve("nested/design.bhaus")
	if problem != nil {
		t.Fatal(problem)
	}
	if err := os.Rename(filepath.Join(root, "nested"), filepath.Join(root, "original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "nested")); err != nil {
		t.Skip(err)
	}
	if data, err := server.fs.root.ReadFile(name); err == nil {
		t.Fatalf("root followed replaced directory: %s", data)
	}
}
