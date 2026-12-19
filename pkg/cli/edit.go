package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/sjsone/bhaus-util/internal/document"
)

func handleEdit(args []string) int {
	if len(args) == 0 {
		editUsage(os.Stderr)
		return 1
	}
	if isHelpFlag(args[0]) {
		editUsage(os.Stdout)
		return 0
	}
	if args[0] != "intent" {
		fmt.Fprintf(os.Stderr, "bhaus-util edit: unknown subcommand %q\n", args[0])
		editUsage(os.Stderr)
		return 1
	}
	return handleEditIntent(args[1:])
}

type intentTexts []string

func (v *intentTexts) String() string { return strings.Join(*v, "; ") }
func (v *intentTexts) Set(text string) error {
	*v = append(*v, text)
	return nil
}

func handleEditIntent(args []string) int {
	if len(args) > 0 && isHelpFlag(args[0]) {
		editIntentUsage(os.Stdout)
		return 0
	}
	fs := flag.NewFlagSet("edit intent", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { editIntentUsage(os.Stderr) }
	targetName := fs.String("target", "", "fully qualified function or owner/method name")
	var set, appendTexts intentTexts
	fs.Var(&set, "set", "replace the full intent list; repeat for multiple intents")
	fs.Var(&appendTexts, "append", "append an intent; may be repeated")
	replace := fs.Int("replace", 0, "replace the numbered intent (starting at 1); requires --text")
	remove := fs.Int("remove", 0, "remove the numbered intent (starting at 1)")
	text := fs.String("text", "", "replacement text for --replace")
	clear := fs.Bool("clear", false, "remove all intents on the target")
	write := fs.Bool("write", false, "save the formatted document in place")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 1
	}
	fail := func(err error) int {
		fmt.Fprintf(os.Stderr, "bhaus-util edit intent: %v\n", err)
		return 1
	}
	for _, arg := range fs.Args() {
		if strings.HasPrefix(arg, "-") {
			return fail(fmt.Errorf("%q looks like a flag after a file path; put all flags before the file path", arg))
		}
	}
	if fs.NArg() != 1 {
		return fail(fmt.Errorf("requires exactly one .bhaus file"))
	}
	if strings.TrimSpace(*targetName) == "" {
		return fail(fmt.Errorf("--target is required"))
	}
	seen := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	operations := 0
	for _, name := range []string{"set", "append", "replace", "remove", "clear"} {
		if seen[name] {
			operations++
		}
	}
	if operations != 1 {
		return fail(fmt.Errorf("choose exactly one operation: --set, --append, --replace, --remove or --clear"))
	}
	if seen["text"] != seen["replace"] {
		return fail(fmt.Errorf("--replace and --text must be used together"))
	}
	if seen["replace"] && *replace < 1 || seen["remove"] && *remove < 1 {
		return fail(fmt.Errorf("intent numbers start at 1"))
	}
	if seen["clear"] && !*clear {
		return fail(fmt.Errorf("--clear must be true"))
	}
	doc, err := document.Load(fs.Arg(0))
	if err != nil {
		return fail(err)
	}
	target, err := doc.IntentTarget(*targetName)
	if err != nil {
		return fail(err)
	}
	switch {
	case seen["set"]:
		err = doc.SetIntents(target, set...)
	case seen["append"]:
		err = doc.AppendIntents(target, appendTexts...)
	case seen["replace"]:
		err = doc.ReplaceIntent(target, *replace-1, *text)
	case seen["remove"]:
		err = doc.RemoveIntent(target, *remove-1)
	case seen["clear"]:
		err = doc.SetIntents(target)
	}
	if err != nil {
		return fail(err)
	}
	if *write {
		if err := doc.Save(fs.Arg(0)); err != nil {
			return fail(err)
		}
		return 0
	}
	content, err := doc.Bytes()
	if err != nil {
		return fail(err)
	}
	if _, err := os.Stdout.Write(content); err != nil {
		return fail(err)
	}
	return 0
}

func editUsage(w io.Writer) {
	fmt.Fprint(w, `bhaus-util edit: edit an existing BHaus document through its AST

Usage:
  bhaus-util edit intent [flags] <file.bhaus>

Subcommands:
  intent   Set, append, replace, remove or clear functional intents

Run "bhaus-util edit intent --help" for operations and examples.
`)
}

func editIntentUsage(w io.Writer) {
	fmt.Fprint(w, `bhaus-util edit intent: edit the intents of a method or function

Usage:
  bhaus-util edit intent --target <name> <operation> [--write] <file.bhaus>

Target:
  Functions use their full contextual name, e.g. Domain/lookup.
  Methods use the owner's full contextual name plus /method, e.g.
  Domain/UserRepository/findById. The name must identify exactly one method or
  function in the given file. Overloaded and ambiguous targets are rejected.

Operations (choose exactly one):
  --set <text>          Replace the full intent list; repeat in the desired order
  --append <text>       Append an intent; may be repeated
  --replace <number>   Replace one intent; requires --text <text>
  --remove <number>    Remove one intent
  --clear              Remove all intents on the target

Options:
  --target <name>      Required fully qualified function or owner/method name
  --text <text>        Replacement text, used only with --replace
  --write              Save the full formatted document in place

Intent numbers start at 1 and count only the target's > lines. Text must be
nonempty and fit on one line; omit the leading >. All flags must precede the
file path. By default, the full formatted result is printed to stdout and the
file is unchanged. Comments are retained and INCLUDE targets are not edited.
Syntax is validated; use "bhaus-util lint" for fileset semantic checks.

Examples:
  bhaus-util edit intent --target Domain/lookup --set "return the user" model.bhaus
  bhaus-util edit intent --target Domain/lookup --append "return null when absent" model.bhaus
  bhaus-util edit intent --target Domain/lookup --replace 1 --text "return the active user" model.bhaus
  bhaus-util edit intent --target Domain/lookup --remove 2 --write model.bhaus
  bhaus-util edit intent --target Domain/lookup --clear --write model.bhaus
`)
}
