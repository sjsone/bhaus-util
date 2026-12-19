package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPArgumentsAndHelp(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file.bhaus")
	if err := os.WriteFile(file, []byte("VERSION 0.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{}, {"--workspace", ""}, {"--workspace", file}, {"--workspace", file + "-missing"},
		{"--workspace", t.TempDir(), "extra"}, {"--workspace", t.TempDir(), "--workspace", t.TempDir()},
		{"--root", t.TempDir()},
	} {
		code := -1
		var stderr string
		stdout := captureStdout(t, func() {
			stderr = captureStderr(t, func() { code = Run(append([]string{"bhaus-util", "mcp"}, args...)) })
		})
		if code != 1 || stdout != "" || stderr == "" {
			t.Fatalf("args %q: code %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
	for _, args := range [][]string{{"mcp", "--help"}, {"help", "mcp"}} {
		code := -1
		out := captureStdout(t, func() { code = Run(append([]string{"bhaus-util"}, args...)) })
		if code != 0 || !strings.Contains(out, "--workspace") || !strings.Contains(out, "preview_intent_edit") {
			t.Fatalf("help %q: %d %s", args, code, out)
		}
	}
}

// The helper exits before the Go test harness can print anything on stdout.
func TestMCPSubprocess(t *testing.T) {
	if os.Getenv("BHAUS_MCP_TEST_HELPER") != "1" {
		return
	}
	os.Exit(Run([]string{"bhaus-util", "mcp", "--workspace", os.Getenv("BHAUS_MCP_TEST_WORKSPACE")}))
}

func TestMCPStdioProcess(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "model.bhaus"), []byte("VERSION 0.4\nFUNCTION lookup()\n    > return a user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMCPSubprocess$")
	cmd.Env = append(os.Environ(), "BHAUS_MCP_TEST_HELPER=1", "BHAUS_MCP_TEST_WORKSPACE="+root)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	client := protocol.NewClient(&protocol.Implementation{Name: "stdio-test"}, nil)
	session, err := client.Connect(ctx, &protocol.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		session.Close()
		t.Fatal(err)
	}
	if len(listed.Tools) != 5 {
		session.Close()
		t.Fatalf("unexpected tool count %d", len(listed.Tools))
	}
	response, err := session.CallTool(ctx, &protocol.CallToolParams{Name: "get_intents", Arguments: map[string]any{"path": "model.bhaus", "target": "lookup"}})
	if err != nil || response.IsError {
		session.Close()
		t.Fatalf("tool call: %v, %+v", err, response)
	}
	if err := session.Close(); err != nil {
		t.Fatalf("close: %v; stderr: %s", err, stderr.String())
	}
	if cmd.ProcessState == nil || !cmd.ProcessState.Success() {
		t.Fatalf("server did not stop cleanly on stdin EOF: %v; stderr: %s", cmd.ProcessState, stderr.String())
	}
}
