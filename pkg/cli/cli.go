// Package cli implements bhaus-util command dispatch, subcommands and log setup.
//
// Handlers return exit codes instead of terminating the process so they can be called from tests.
package cli

import (
	"fmt"
	"os"

	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/scaffold"
	"github.com/sjsone/bhaus-util/pkg/version"
)

// Run dispatches args to a subcommand. args must start with the program name (i.e. os.Args). Run returns the process exit code. main should pass the result straight to os.Exit.
func Run(args []string) int {
	if len(args) < 2 {
		printUsage()
		return 1
	}

	command := args[1]

	switch command {
	case "lint":
		return handleLint(args[2:])
	case "scaffold":
		return handleScaffold(args[2:])
	case "import":
		return handleImport(args[2:])
	case "edit":
		return handleEdit(args[2:])
	case "ls":
		return handleLS(args[2:])
	case "mcp":
		return handleMCP(args[2:])
	case "skills":
		fmt.Printf("  using `skill` command instead\n")
		fallthrough
	case "skill":
		return handleSkill(args[2:])
	case "version", "--version", "-v":
		fmt.Printf("bhaus-util %s\n", version.String())
		return 0
	case "help", "-h", "--help":
		// `bhaus-util help <command>` shows that command's detailed help.
		if len(args) >= 3 {
			if args[2] == "edit" && len(args) >= 4 {
				return handleEdit([]string{args[3], "--help"})
			}
			return helpFor(args[2])
		}
		printUsage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "bhaus-util: unknown command %q\n\n", command)
		printUsage()
		return 1
	}
}

func isHelpFlag(arg string) bool {
	return arg == "-h" || arg == "--help" || arg == "help"
}

// helpFor prints the detailed help for a single subcommand. It backs `bhaus-util help <command>` (equivalent to `bhaus-util <command> --help`).
func helpFor(command string) int {
	switch command {
	case "lint":
		lintUsage(os.Stdout)
	case "scaffold":
		scaffoldUsage(os.Stdout)
	case "import":
		importUsage(os.Stdout)
	case "edit":
		editUsage(os.Stdout)
	case "ls":
		lsUsage(os.Stdout)
	case "mcp":
		mcpUsage(os.Stdout)
	case "skill":
		skillUsage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "bhaus-util: unknown command %q\n\n", command)
		printUsage()
		return 1
	}
	return 0
}

// printUsage prints the command overview and examples; each subcommand provides its own flag help.
func printUsage() {
	fmt.Printf(`bhaus-util: tooling for the BHaus modelling language

Parses .bhaus files into a typed AST and drives everything built on it: the
editor language server, linting, source importing and target-language scaffolding.

Usage:
  bhaus-util <command> [flags] [arguments]

Commands:
  ls          Run the language server over stdio (started by editors, not humans)
  mcp         Serve MCP tools for an explicitly configured workspace
  lint        Check .bhaus files or a project for problems
  import      Create .bhaus designs from existing source code
  edit        Edit functional intents in an existing .bhaus document
  scaffold    Generate rough target-language source from .bhaus declarations
  skill       Manage agentic skill for BHaus support
  version     Print the build version
  help        Show this message or "help <command>" for one command's details

Examples:
  # See what a command expects
  bhaus-util scaffold --help

  # Generate Go from a model and print it to stdout
  bhaus-util scaffold go domain/user.bhaus

  # Create BHaus designs from the Go packages under ./pkg
  bhaus-util import go --out-dir design ./pkg

  # Create BHaus designs from a Swift package
  bhaus-util import swift --out-dir design ./Sources

  # Create BHaus designs from a PHP 8 application
  bhaus-util import php --out-dir design ./src

  # Generate TypeScript for every .bhaus file into a directory tree
  bhaus-util scaffold typescript --out-dir ./gen domain/*.bhaus

Import languages: %v.
Scaffold languages: %v (plus any YAML defs found in --template-dir).

Run "bhaus-util <command> --help" for flags, defaults and per-command examples.
`, importer.Available(), scaffold.Available())
}
