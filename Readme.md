# BHaus util

`bhaus-util` is the toolset for the BHaus modelling language.

```bhaus
VERSION 0.4

STRUCT Domain/Entity/User:
    PUBLIC id: Integer
    PUBLIC email: String
    PUBLIC roles: Array[String]
    PUBLIC manager: ?Integer
```

It parses `.bhaus` files into a typed AST and can extract `.bhaus` designs from
existing source. The toolset includes the editor language server, MCP server, linter,
source importer, intent editor and code scaffolder.

The toolset is written in Go.
The pipeline has three stages:

1. tree-sitter builds a concrete syntax tree
2. the parser converts it to a typed AST
3. the analysis layer resolves references

## Quick Start

You need Go 1.27 or later.

1. Build the command-line tool:
   ```bash
   go build -o bin/bhaus-util ./cmd/bhaus-util
   ```
2. Check a file for problems:
   ```bash
   ./bin/bhaus-util lint bhaus/examples/user.bhaus
   ```
3. Generate code from a model:
   ```bash
   ./bin/bhaus-util scaffold go bhaus/examples/user.bhaus
   ```
4. Import an existing Go package as a BHaus design:
   ```bash
   ./bin/bhaus-util import go --out-dir design ./pkg/model
   ```

Run `./bin/bhaus-util help` for the full command list. Run
`./bin/bhaus-util help <command>` for one command's flags and examples.

## Language

BHaus is a textual language for software design.
A `.bhaus` file declares types, signatures and architecture.
It is a design document, not source code.

The tools read these declarations:

- **Simple types**: `String`, `Integer`, `Float`, `Boolean`, `Bits<N>` and
  more.
- **Structural types**: `STRUCT`, `PROTOCOL` and `CLASS`.
- **Functions**: top-level `FUNCTION` and methods on a structural type.
- **C4 model**: `SYSTEM`, `CONTAINER`, `COMPONENT` and `CONNECTION`.

For the full grammar, read the language specification in the `bhaus/` directory.

## Modes

The toolset exposes the following commands.

### Language Server (`ls`)

The `ls` command starts the language server. It talks over stdio. An editor starts it, not a human.
It uses the [glsp](https://github.com/tliron/glsp) library for the LSP protocol.

The server gives these editor features:

- Go to definition.
- Find references.
- Document symbols and workspace symbols.
- Hover information.
- Completion.
- On-type formatting.
- Diagnostics from the linter.

Flags:

- `--log-file <path>`: write logs to this file.
- `--log-verbosity <int>`: set the log level. `0` is Notice, `1` is Info, `2`
  is Debug and `-4` turns logging off.

```bash
./bin/bhaus-util ls --log-file /tmp/bhaus-util.log --log-verbosity 1
```

### MCP server (`mcp`)

Run the Model Context Protocol server for one explicitly selected workspace:

```bash
./bin/bhaus-util mcp --workspace /path/to/project
```

The workspace is required and remains fixed for the process. Use `--workspace .`
explicitly to select the launch directory. MCP messages use stdin/stdout;
diagnostics use stderr.

The server exposes `list_targets`, `get_intents`, `preview_intent_edit`,
`edit_intents` and `lint`. Import and scaffold are CLI commands.
Tool paths are workspace-relative. Paths, symlinks and INCLUDE resolution stay
within that workspace; INCLUDE patterns remain relative to their containing file.

Read intents to obtain the document revision before editing. Preview and apply
accept the same `path`, `target`, `expectedRevision` and `operation` fields.
Exactly one operation is allowed: `{"set":["…"]}`, `{"append":["…"]}`,
`{"replace":{"number":1,"text":"…"}}`, `{"remove":1}` or `{"clear":true}`.
Intent numbers start at 1. Stale revisions are rejected. Saving reprints the whole
AST, retains comments and permissions and leaves INCLUDE targets unchanged.

For clients using an `mcpServers` configuration, launch the server with explicit
binary and workspace paths:

```json
{
  "mcpServers": {
    "bhaus": {
      "command": "/absolute/path/to/bhaus-util",
      "args": ["mcp", "--workspace", "/absolute/path/to/project"]
    }
  }
}
```

### Lint

The `lint` command checks files or a whole project for problems. With no paths,
it searches the current directory recursively for `.bhaus` files.

```bash
./bin/bhaus-util lint
./bin/bhaus-util lint ./design
./bin/bhaus-util lint domain/ services/
./bin/bhaus-util lint domain/user.bhaus
./bin/bhaus-util lint --format json ./design
```

Selected files share one reference scope so declarations can resolve across
the project. Overlapping inputs are checked once, with diagnostics ordered by
file and source position. INCLUDEs outside the selection are loaded as reference
context; their diagnostics are reported only when those files are selected too.
Single-file linting continues to check just the named file with its INCLUDEs as
context.

Directory searches skip hidden directories, `vendor`, `node_modules` and
symlinks. Pass a skipped file or directory explicitly to select it.
No `.bhaus` files found, unreadable selected paths or error diagnostics exit with
code `1`. Warnings alone exit with code `0`. The default output is text;
`--format json` emits a diagnostic array with 1-based line and column numbers.

### Edit intents

`edit intent` edits a method or function through the AST and reprints the whole
document. The default output is stdout; `--write` saves the file in place.
Put all flags before the file path.

```bash
./bin/bhaus-util edit intent --target Domain/Repository/findById --set "return the user with the given id" model.bhaus
./bin/bhaus-util edit intent --target Domain/Repository/findById --append "return null when absent" --write model.bhaus
./bin/bhaus-util edit intent --target Domain/Repository/findById --replace 1 --text "return the active user" --write model.bhaus
./bin/bhaus-util edit intent --target Domain/Repository/findById --remove 2 --write model.bhaus
```

Choose one operation per invocation: `--set` replaces the full list and may be
repeated; `--append` adds intents and may be repeated; `--replace` changes one
intent using `--text`; `--remove` deletes one intent; `--clear` removes all.
Intent numbers start at 1 and count only the target's intent lines.

Targets are exact contextual function names or `Owner/method` paths in the named
file. Missing and ambiguous targets, including overloads, are rejected. Comments
are retained and included files are not edited. Output syntax is validated; run
`bhaus-util lint` for semantic checks across the complete fileset.

### Scaffold

The `scaffold` command generates target-language source from a model.
It maps each declaration to types and method signatures.
Each method body is a stub. By default the tool streams the result to stdout.
With `--out-dir` it writes files instead.

```bash
# Print Go for one file to stdout
./bin/bhaus-util scaffold go bhaus/examples/user.bhaus

# Write TypeScript for every model into a directory
./bin/bhaus-util scaffold typescript --out-dir ./gen bhaus/examples/*.bhaus
```

The built-in languages are `go`, `typescript` and `php`.
You can add more with YAML definitions in the template directory.

TypeScript writes one exported declaration per module and preserves qualified
names in file paths: `A/User` and `B/User` become `A/User.ts` and `B/User.ts`.
References to generated types use relative imports, with aliases when names
overlap. Unresolved and external types still need refinement.

All scaffold output paths are checked before anything is emitted. Duplicate
paths, paths differing only by case and file/directory conflicts fail with a
collision diagnostic. The case check keeps generated output portable across
case-sensitive and case-insensitive filesystems.

### Import

The `import` command extracts design declarations from existing source code.
It writes `.bhaus` documents at the source language's natural unit (a Go
package or Swift source file), preserving the source directory structure when
`--out-dir` is used. Without `--out-dir`, it streams the generated design to
stdout.

```bash
# Print a design for one Go package
./bin/bhaus-util import go ./pkg/model

# Import several package trees into ./design
./bin/bhaus-util import go --out-dir ./design ./cmd ./pkg

# Import Swift and SwiftUI source files
./bin/bhaus-util import swift --out-dir ./design ./Sources

# Import a PHP 8 application
./bin/bhaus-util import php --out-dir ./design ./src
```

Go, PHP 8 and Swift are built-in import languages. The Go importer uses Go's
syntax tree and emits one design per package. The PHP and Swift importers use
delimiter-aware lexers and declaration parsers and emit one design per source
file. PHP resolves namespaces, `use` aliases and constructor-promoted properties;
Swift recognizes SwiftPM module boundaries and handles SwiftUI property wrappers
and framework conformances. All importers skip tests and generated files, map
source types, functions and methods and add `EXTERN` and `INCLUDE` declarations
where needed.
Doc comments become imperative functional intent lines. Explicit `// TODO:`,
`// >` and `// Intent:` contracts are preserved and combined with non-duplicate
behavior from doc comments, up to three intents. An output with no importable
declarations is not written; the command reports the skipped path and reason on
stderr.

### Skill

The `skill` command manages the bundled agentic skills for BHaus. `bhaus`
teaches an AI agent to generate and update code from `.bhaus` files;
`bhaus-import` teaches it to create and refine `.bhaus` designs from existing
source, using the Go, PHP or Swift importer when applicable.

```bash
# Install into a known agent's skill directory
./bin/bhaus-util skill install bhaus --agent claude

# Install the source-to-design workflow
./bin/bhaus-util skill install bhaus-import --agent claude

# Or into an explicit directory
./bin/bhaus-util skill install bhaus --dir ./.claude/skills
```

The skills are embedded in the binary so installing one only copies files. It
needs no network access.

### Version

The `version` command prints the build identity: the release version, the commit
it was built from, the platform and the Go version. An unstamped local build
reports `dev`.

```bash
./bin/bhaus-util version
# bhaus-util 0.1.0 (a1b2c3d) darwin/arm64 go1.24.3
```

## Development

### Release

Package version exposes the build identity of the bhaus toolchain.

Version and Commit are overwritten at link time by the release build so this
package must stay a stdlib-only leaf: both pkg/cli (for the `version`
subcommand) and pkg/lsp (for the LSP ServerInfo handshake) read it, which is
why the values do not live in package main: an -X flag aimed at main cannot
reach either of them.

```bash
go build -ldflags "-X github.com/sjsone/bhaus-util/pkg/version.Version=1.2.3 \
                   -X github.com/sjsone/bhaus-util/pkg/version.Commit=$(git rev-parse --short HEAD)"
```
