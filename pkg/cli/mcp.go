package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/sjsone/bhaus-util/pkg/mcp"
)

func handleMCP(args []string) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { mcpUsage(os.Stderr) }
	var workspace string
	count := 0
	fs.Func("workspace", "required project directory, fixed for the lifetime of the server", func(value string) error {
		count++
		workspace = value
		return nil
	})
	if len(args) > 0 && isHelpFlag(args[0]) {
		mcpUsage(os.Stdout)
		return 0
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	if count != 1 || fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "bhaus-util mcp: require one --workspace value and no positional arguments")
		return 1
	}
	server, err := mcp.NewServer(workspace)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bhaus-util mcp: %v\n", err)
		return 1
	}
	defer server.Close()
	if !server.RunStdio() {
		return 1
	}
	return 0
}

func mcpUsage(w io.Writer) {
	fmt.Fprint(w, `bhaus-util mcp: serve BHaus tools over the Model Context Protocol

Usage:
  bhaus-util mcp --workspace <directory>

Options:
  --workspace <directory>   Required project directory. Use . explicitly for the
                            launch directory. The workspace stays fixed.

Tools:
  list_targets          List a design's functions, methods, signatures and revisions
  get_intents           Read an exact target's numbered intents
  preview_intent_edit   Preview an edit and full-document formatting diff
  edit_intents          Apply one revision-checked intent edit atomically
  lint                  Check a design with its confined INCLUDE context

All tool paths are relative to the workspace. Intent numbers start at 1.
Import and scaffold remain CLI commands. MCP messages use stdin/stdout;
diagnostics use stderr. The server stops when stdin closes or it is cancelled.

Example:
  bhaus-util mcp --workspace /path/to/project
`)
}
