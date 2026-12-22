---
name: bhaus-import
description: >-
  Convert existing source code into .bhaus design documents. This is the
  reverse of the bhaus skill, which generates code from designs. Use this skill
  when the user has code and wants a .bhaus design for it, even if the user
  does not say "bhaus". Example requests: "convert this Go code to a design",
  "write a .bhaus design for my PHP project", "import my Swift types into
  bhaus", "reverse engineer this codebase", "document my architecture", "make
  a bhaus model of our services", "I need a design doc for this code". The
  goal is .bhaus files made from code. It is never code made from .bhaus
  files.
---

# Convert source code to BHaus designs

A `.bhaus` file is a design document. It is not a copy of the code.
An import extracts three things from the code:

- the types,
- the signatures,
- the intended behaviour.

It drops the rest. This skill turns source code into `.bhaus` files that
describe the same system. `bhaus-util import` provides structural first passes
for Go, PHP 8 and Swift/SwiftUI. For other languages, perform the mapping
manually.

## Why import instead of writing the design by hand

- The code shows the true system. Read the code to get exact type names,
  signatures and relations. A design written from memory risks inventing a
  system that the code does not match.
- The `bhaus` skill regenerates code from a design. `bhaus-util scaffold`
  builds the skeleton. A code generator fills the bodies from the `>` intent
  lines. So a good import produces a design from which the original code can
  be regenerated.
- Intent lines are the heart of the import. Everything else is shape.

## What you produce

Write one or more `.bhaus` files for each source module or package. Write the
files into a `design/` directory that mirrors the source tree. Go uses one file
per package; the PHP and Swift importers use one file per source file so
cross-file relationships stay explicit through `INCLUDE`. A module is the unit
that the source language names: a Go package, a PHP namespace or a Swift module.

- Name Go files after the package, in lower case (`model.bhaus`); name PHP and
  Swift files after the source stem in lower camel case (`UserRepository.php`
  or `.swift` → `userRepository.bhaus`).
- Build each type's contextual name from the source namespace path plus the
  type name.
  - Go package `model`, type `User` → `Model/User`.
  - PHP namespace `App\Domain\User`, class `User` → `Domain/User/User`. Drop
    the vendor prefix `App\`.
  - Swift type `User` with no module → `User`.
- Resolve cross-file references with `INCLUDE`. Name the file when you know
  it: `INCLUDE user.bhaus`. Use a glob (`INCLUDE *`) only when the set is
  open, for example when more files may join the directory later. The glob is
  relative to the current file.

## The import workflow

Follow these steps in order.

1. Set the scope before you read code. Default scope: everything the user
   names. Drop tests, generated code, vendored code, third-party code, build
   files and config files. A design document is a selective view. If the
   user names nothing specific, ask. Or state your scope and let the user
   correct it.
2. When the source language is supported, run the importer to create the
   structural first pass. Go, PHP 8 and Swift (including SwiftUI) are supported:

   ```bash
   bhaus-util import go --out-dir design <path>...
   bhaus-util import php --out-dir design <path>...
   bhaus-util import swift --out-dir design <path>...
   ```

   Paths may be files or directories; directories are searched recursively.
   Go writes one `.bhaus` file per package. PHP and Swift write one per source
   file and link cross-file types with `INCLUDE`; PHP resolves namespaces and
   imports, while Swift recognizes SwiftPM modules and maps SwiftUI wrappers to
   their wrapped properties. All mirror the source tree below `design/`. They
   skip tests, generated source, vendored code,
   `testdata`, hidden directories and outputs with no importable declarations.
   A skipped output is reported with its path and reason, for example:

   ```text
   skipped cmd/tool/main.bhaus: package main has no importable declarations
   ```

   Do not create an empty `.bhaus` file for a skipped package. The command
   does not remove stale output from an earlier run; remove such a file only
   when it is clearly generated output and the user wants the output tree
   synchronized.
3. Read whole source files. Do not read snippets. For each type, read its
   callers and importers too. Relations that span files belong in the design:
   who implements an interface, who constructs what.
4. Review and refine the generated design. The importer determines syntax and
   shape; it cannot replace reading bodies and call sites for domain intent,
   roles or architectural judgment. For an unsupported language, create this
   first pass manually using the mapping table and the per-language guide in
   `references/`.
5. Write or correct intent lines from each method body. See _Intent lines_.
   This step gives the import its value.
6. Check source comments for roles. A comment such as `// User is an account
   holder` states a role. Apply the _Roles and protocols_ rule. Do not drop a
   role that the source states.
7. Lay out the files. Split by module. Add `VERSION`, `INCLUDE` and `EXTERN`
   as needed. Write the declarations.
8. Verify with the linter. Run `bhaus-util lint` on every file you wrote. Fix
   what it reports. See _Verify_.

## Update a design from Git changes

Use the same source scope and output directory as the original import:

```bash
bhaus-util import go --git-staged --out-dir design ./pkg
bhaus-util import php --git-last 3 --out-dir design ./src
bhaus-util import swift --git-from main --git-to HEAD --out-dir design ./Sources
```

Choose one of `--git-staged`, `--git-last N`, or `--git-from REV` (with optional
`--git-to REV`, default HEAD). Staged imports read index contents; revision
imports read the ending commit. Last N means the net comparison `HEAD~N` to
`HEAD`, and requires that history to exist locally.

Changed functions are imported completely. Changes within a class select the
whole class; Go methods select their receiver type and its scoped methods.
Surrounding scoped source is read for type resolution, while optional inference
runs only for selected declarations. Existing outputs preserve unrelated
declarations, but replace refinements within selected declarations. New output
files include all local declarations. Removed declarations are removed from
existing designs; emptied files keep their version directive. Syntax errors in
an affected existing design prevent its replacement; earlier completed files remain. Stdout without `--out-dir` contains
a partial design for review and reports removals on stderr.

Review and lint affected designs using the same workflow as a full import.

## Progressive output

The CLI indexes source context, then consumes complete design documents one at a
time. Optional inference runs per output. Each output passes local lint checks
before an atomic write; reference and conformance checks run after generation,
when included outputs exist. Earlier files remain written if later generation,
validation, or final cross-file lint fails. Warnings are reported on stderr.

Stdout includes a `# ==== path ====` comment before each document, including a
single output. Temporary files supply validation and Git comparison context;
generated document contents do not accumulate as one in-memory result in the CLI.
Source indexing and final semantic analysis still use memory. Review and lint
again after refining imported designs.

## Mapping source concepts to BHaus

| Source concept | BHaus form |
| --- | --- |
| namespace / package / module | `/`-separated path prefix. Drop vendor prefixes. |
| struct, record, data class | `STRUCT` |
| interface / protocol | `PROTOCOL` |
| class | `CLASS` |
| free function | `FUNCTION` at the top level |
| method | method. No keyword. Write visibility + name + parentheses. |
| single inheritance | `EXTENDS` |
| implements / conformance | `IMPLEMENTS`. Keep domain protocols only. Drop framework protocols. |
| override | `OVERRIDE` before the visibility keyword |
| nullable / optional / pointer / nil | leading `?`: `?String` |
| array / list / vector / slice | `Array[T]` |
| map / dictionary | no BHaus type. Model it as `Array[Struct]` or `EXTERN` it. |
| enum | Use `ENUM` with named `CASE` members when the source has plain cases. Retain `EXTERN` for payloads or backing values the design cannot represent. |
| generics | no BHaus generics. Use the concrete type when the code binds one. Use `EXTERN` when it does not. |
| static method | top-level `FUNCTION` with the class path as prefix |
| `(T, error)` returns | `?T`. Put the failure cases in the intent line. |
| void / unit / no return | no return type on the declaration |
| boolean / integer / float / string | `Boolean` / `Integer` / `Float` / `String`. Integer widths collapse. |

Map visibility directly: `public` → `PUBLIC`, `private` → `PRIVATE`,
`protected` → `PROTECTED`. For languages without these keywords: Go exported →
`PUBLIC`; Go unexported → `PRIVATE`; Swift `internal` → `PUBLIC`, because
module-visible means in-design. Drop language modifiers that say nothing about
design shape: `final`, `async`, `throws`, `mutating`, `readonly`. Keep type
and method names as the source spells them. Note the naming convention: type
names start uppercase. Function and method names start lowercase. If the
source breaks the convention, rename at the boundary of the design and note
the rename in a comment.

## Intent lines

An intent line is an indented `> ...` line under a method or function. It
describes the intended behaviour in prose. Imported intents are the contract
for regeneration: `scaffold` copies them into `// TODO:` stubs and the `bhaus`
skill implements them. A reader must be able to reimplement the body from the
intent alone.

- Write intent as an imperative command. Read the whole body and write one to
  three lines that say **what** the method does, not how: `> return the user
  with the given id`, `> add the role when it is not already present`,
  `> return null when no user matches`.
- Preserve explicit contracts from source comments: `// TODO: ...`, `// > ...`
  and `// Intent: ...`. For Go, the importer combines them with non-duplicate
  behavior inferred from the declaration's doc comment, explicit contracts
  first, up to three intents. A doc sentence that cannot be written as a
  behavioral command remains a `#` comment. Review the combined result against
  the implementation; comments are evidence, not a substitute for reading it.
- Fold failure cases into the intents. An error return in the source becomes
  `> return null when ...` or `> return whether ... succeeded`. Do not write
  `Unknown` or a fake type for it.
- A trivial body, such as a field accessor, gets a short intent or none.
- Never paste code into an intent line. If the body is too complex for a
  short intent, the behaviour needs a comment, not a longer intent.

## Resolution discipline: EXTERN vs INCLUDE

The linter reports an error when a reference resolves to nothing or to more
than one declaration. Every type you mention must resolve to exactly one
declaration: your declaration, an included file's declaration or an
`EXTERN`.

- Types you define → declare them in a `.bhaus` file.
- Types defined in another file of the same design → `INCLUDE` that file.
- Types you deliberately do not design (framework, platform or third-party
  types, such as `UUID`, HTTP requests and responses, database handles,
  dependency containers) → write one `EXTERN <Name>` line for each. Put a `#`
  comment **above** the `EXTERN` line that says what the type is. The line
  below the extern belongs to the next declaration. This is the normal case
  for framework-heavy code.
- Declare each `EXTERN` once, in the file that owns it. `INCLUDE` joins the
  files into one fileset. So a second `EXTERN UUID` in an included file causes
  `duplicate-decl` and makes every `UUID` reference ambiguous. Other files see
  the extern through `INCLUDE`.
- Enums and generics follow the mapping table. Document any source detail left out.

## Roles and protocols

A source comment or name sometimes states a role: `// User is an account
holder`, `acts as a connector`. A role is a design idea that the code may not
name. Decide and show the decision in the design.

- Promote the role to a `PROTOCOL` when the role has members of its own.
  Members can be: capabilities used through a shared interface, fields shared
  by several types or operations that belong to the role, not to one type.
  The concrete type then declares `IMPLEMENTS`. A type that implements must be
  a `CLASS`. So a promoted role can turn a `STRUCT` into a `CLASS`. Code that
  already shows the role as an interface or a union is a strong signal to
  promote.
- Keep the role as a comment when it is only a label with no capabilities
  beyond the type's own members. Say so. Do not copy the source comment
  unchanged: `# The source calls User an account holder; the role carries no
  members of its own so it stays a comment.`

Do not invent an empty `PROTOCOL` to make a label look structural. Do not
drop a role that the source states.

## What to leave out

The design shows the shape and the intent. It does not show everything.

- Method bodies. They become intent lines, never code.
- Tests, generated code, vendored code, build files and config files.
- Constructors that only assign fields. Keep the fields. Drop the
  constructor. A constructor that does real work (validation, invariants,
  defaults) keeps that purpose as a comment on the type or as an intent on a
  factory function.
- Private helpers. Keep a helper that encodes a domain rule. Drop a helper
  that only moves data.
- Framework protocol conformances: `Codable`, `Sendable`, `Serializable` and
  similar. Keep protocols that the domain defines.
- Implementation markers: `final`, `async`, `throws`, `mutating`, static
  keywords, singletons.

If you cannot tell the purpose of a type or a member, ask the user. Do not
guess.

## C4 model (optional)

The language supports the C4 model (`SYSTEM`, `CONTAINER`, `COMPONENT`,
`CONNECTION`) for architecture-level views. Produce it only when two things
are true: the code shows clear boundaries (an app with controllers, services
and repositories or modules with real call graphs) and the user wants
architecture in the design. Derive connections from imports and real call
sites. Never guess a connection that the code does not show.

## Verify

`bhaus-util lint <file.bhaus>` checks each file and follows its `INCLUDE`s.
Run it on every file you wrote. Find the binary in one of three places:

- on `PATH`,
- built at `bhaus-util/bin/bhaus-util`,
- run with `go run ./cmd/bhaus-util` from the `bhaus-util/` directory.

The command is the same in all three cases.

- Errors (`syntax`, `unresolved-ref`, `duplicate-decl`) must be zero. One
  error means the design is wrong.
- Warnings are conventions, not failures. Still, fix them. `naming` (type
  names uppercase, function and method names lowercase) is part of the design
  contract. `structure` (`VERSION` first) is easy to satisfy. `unknown-type`
  means you wrote `Unknown` where a real type exists.

## Language-specific guides

The mapping table covers any language. For Go, PHP and Swift, the
`references/` directory holds a worked example (source before, design after)
plus the language details:

- `references/go.md`
- `references/php.md`
- `references/swift.md`

For other languages, follow the table and the workflow. The three guides show
the expected depth of the result.

## Full language specification

`references/language-spec.md` is the annotated grammar reference. Read it when
the linter reports something you do not know. Read it for edge cases: unions,
`Bits<N>`, nested arrays, connection shorthand.
