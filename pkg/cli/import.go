package cli

import (
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sjsone/bhaus-util/pkg/importer"
	_ "github.com/sjsone/bhaus-util/pkg/importer/language" // registers built-in importers
	"github.com/sjsone/bhaus-util/pkg/inference"
)

// handleImport reads source files and emits BHaus design documents. Flags must precede source paths for the same reason as the scaffold command: Go's flag package stops parsing at the first positional argument.
func handleImport(args []string) int {
	if len(args) < 1 || isHelpFlag(args[0]) {
		out := os.Stderr
		code := 1
		if len(args) >= 1 && isHelpFlag(args[0]) {
			out, code = os.Stdout, 0
		}
		importUsage(out)
		return code
	}

	language := args[0]
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { importUsage(os.Stderr) }
	gitOptions := importGitOptions{}
	fs.BoolVar(&gitOptions.staged, "git-staged", false, "import staged declarations from the Git index")
	fs.IntVar(&gitOptions.last, "git-last", 0, "import net changes across the last N commits")
	fs.StringVar(&gitOptions.from, "git-from", "", "base Git revision")
	fs.StringVar(&gitOptions.to, "git-to", "", "ending Git revision (default HEAD)")
	outDir := fs.String("out-dir", "", "write generated .bhaus files here; default: stream to stdout")
	inferenceBaseURL := fs.String("inference-base-url", os.Getenv("BHAUS_INFERENCE_BASE_URL"), "OpenAI-compatible API base URL (env: BHAUS_INFERENCE_BASE_URL)")
	inferenceModel := fs.String("inference-model", os.Getenv("BHAUS_INFERENCE_MODEL"), "model for PHP intent inference (env: BHAUS_INFERENCE_MODEL)")
	inferenceAPIKey := fs.String("inference-api-key", os.Getenv("BHAUS_INFERENCE_API_KEY"), "API key for PHP intent inference (env: BHAUS_INFERENCE_API_KEY)")
	if err := fs.Parse(args[1:]); err != nil {
		return 1
	}
	fs.Visit(func(f *flag.Flag) {
		if strings.HasPrefix(f.Name, "git-") {
			gitOptions.requested = true
		}
		if f.Name == "git-last" {
			gitOptions.lastSet = true
		}
	})
	paths := fs.Args()
	if len(paths) == 0 {
		fmt.Fprintln(os.Stderr, "bhaus-util: import requires at least one source file or directory")
		return 1
	}
	for _, path := range paths {
		if strings.HasPrefix(path, "-") {
			fmt.Fprintf(os.Stderr, "bhaus-util: %q looks like a flag but appears after a source path; put all flags before the source paths\n", path)
			return 1
		}
	}

	imp, err := importer.Get(language)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bhaus-util: %v\n", err)
		return 1
	}
	var sources, previous []importer.SourceFile
	if gitOptions.enabled() {
		previous, sources, err = collectGitImportSources(paths, imp.Extensions(), gitOptions)
	} else {
		sources, err = collectImportSources(paths, imp.Extensions())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "bhaus-util: collecting source files: %v\n", err)
		return 1
	}
	if len(sources) == 0 && !gitOptions.enabled() {
		fmt.Fprintf(os.Stderr, "bhaus-util: no %s source files found under the given paths\n", language)
		return 1
	}

	var result importer.Result
	options := importer.Options{}
	if optionsImp, ok := imp.(importer.OptionsImporter); ok {
		if strings.TrimSpace(*inferenceModel) != "" {
			baseURL := strings.TrimSpace(*inferenceBaseURL)
			if baseURL == "" {
				baseURL = "https://api.mistral.ai/openai/v1"
			}
			options.IntentResolver = &importer.IntentResolver{ClientConfiguration: inference.ClientConfiguration{
				BaseURL: baseURL, APIKey: *inferenceAPIKey, Model: strings.TrimSpace(*inferenceModel),
			}}
		}
		initialOptions := options
		if gitOptions.enabled() {
			initialOptions.IntentResolver = nil
		}
		result, err = optionsImp.ImportWithOptions(sources, initialOptions)
	} else {
		result, err = imp.Import(sources)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "bhaus-util: importing %s: %v\n", language, err)
		return 1
	}
	if gitOptions.enabled() {
		baseline, baselineErr := imp.Import(previous)
		if baselineErr != nil {
			fmt.Fprintf(os.Stderr, "bhaus-util: importing Git baseline: %v\n", baselineErr)
			return 1
		}
		selection, selectionErr := changedImportDeclarations(baseline, result)
		if selectionErr != nil {
			fmt.Fprintf(os.Stderr, "bhaus-util: selecting declarations: %v\n", selectionErr)
			return 1
		}
		if options.IntentResolver != nil && len(selection) > 0 {
			options.DeclarationSelection = selection
			result, err = imp.(importer.OptionsImporter).ImportWithOptions(sources, options)
			if err != nil {
				fmt.Fprintf(os.Stderr, "bhaus-util: importing selected declarations: %v\n", err)
				return 1
			}
		}
		result.Files, err = incrementalImport(baseline, result, *outDir, selection)
		if err != nil {
			fmt.Fprintf(os.Stderr, "bhaus-util: updating Git-selected designs: %v\n", err)
			return 1
		}
		if len(result.Files) == 0 {
			fmt.Fprintln(os.Stderr, "nothing to import")
			return 0
		}
	}
	for _, skipped := range result.Skipped {
		fmt.Fprintf(os.Stderr, "skipped %s: %s\n", skipped.Path, skipped.Reason)
	}
	if len(result.Files) == 0 && len(result.Skipped) > 0 {
		return 0
	}
	if len(result.Files) == 0 {
		fmt.Fprintln(os.Stderr, "bhaus-util: import produced no design documents")
		return 1
	}
	if *outDir == "" {
		streamImportedFiles(os.Stdout, result.Files)
		return 0
	}
	if err := writeImportedFiles(*outDir, result.Files); err != nil {
		fmt.Fprintf(os.Stderr, "bhaus-util: writing files: %v\n", err)
		return 1
	}
	return 0
}

func importUsage(w io.Writer) {
	fmt.Fprintf(w, `bhaus-util import: create BHaus designs from existing source code

Usage:
  bhaus-util import <language> [flags] <path>...

Reads source files in the chosen language and emits .bhaus design documents.
Go output is grouped by package; PHP and Swift output mirror source files and
link cross-file types with INCLUDE. Directories are searched recursively.
Tests, generated source, vendor directories and hidden directories are skipped.
Empty outputs are also skipped and reported on stderr.

Go, PHP and Swift function and method documentation is converted to imperative
functional intents. Explicit // TODO:, // > and // Intent: contracts are
preserved and combined with non-duplicate behavior from doc comments.
Explanatory text that is not a behavioral command remains a BHaus # comment.

Arguments:
  <language>   Source language. One of: %v
  <path>...    One or more source files or directories.

Flags (MUST come before the source paths):
  --out-dir <dir>   Write design files under this directory, preserving the
                    source tree. Default: stream to stdout.
  --git-staged     Select changed declarations from HEAD to the Git index.
  --git-last <N>   Select net changes from HEAD~N to HEAD.
  --git-from <rev> Select changes starting at this revision.
  --git-to <rev>   End revision for --git-from (default: HEAD).
                   Choose one of --git-staged, --git-last, or --git-from.
                   Complete functions/classes are imported, with source context.
                   Existing outputs preserve unrelated declarations. New output
                   files include all declarations for local type resolution.
  --inference-model <name>       Enable PHP LLM intent inference (env: BHAUS_INFERENCE_MODEL).
  --inference-base-url <url>     OpenAI-compatible API base URL (env: BHAUS_INFERENCE_BASE_URL).
  --inference-api-key <key>      API key (env: BHAUS_INFERENCE_API_KEY).

PHP LLM inference is optional. Configure a model to enable it; the default
base URL is https://api.mistral.ai/openai/v1. Inference failures fall back to source
comments and deterministic intents.

Examples:
  # Print a BHaus design for the current Go package
  bhaus-util import go .

  # Import every Go package into a mirrored design tree
  bhaus-util import go --out-dir design ./cmd ./pkg

  # Import a Swift package, including SwiftUI views
  bhaus-util import swift --out-dir design ./Sources

  # Import a PHP 8 application
  bhaus-util import php --out-dir design ./src
`, importer.Available())
}

func collectImportSources(paths, extensions []string) ([]importer.SourceFile, error) {
	exts := make(map[string]bool, len(extensions))
	for _, ext := range extensions {
		exts[strings.ToLower(ext)] = true
	}

	absPaths := make([]string, 0, len(paths))
	baseCandidates := make([]string, 0, len(paths))
	for _, path := range paths {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(absolute)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		absPaths = append(absPaths, absolute)
		if info.IsDir() {
			baseCandidates = append(baseCandidates, absolute)
		} else {
			baseCandidates = append(baseCandidates, filepath.Dir(absolute))
		}
	}
	base := commonDirectory(baseCandidates)

	seen := make(map[string]bool)
	var filenames []string
	for _, path := range absPaths {
		info, _ := os.Stat(path)
		if !info.IsDir() {
			if exts[strings.ToLower(filepath.Ext(path))] && !seen[path] {
				seen[path] = true
				filenames = append(filenames, path)
			}
			continue
		}
		err := filepath.WalkDir(path, func(current string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				name := entry.Name()
				if current != path && (strings.HasPrefix(name, ".") || name == "vendor" || name == "testdata") {
					return filepath.SkipDir
				}
				return nil
			}
			if exts[strings.ToLower(filepath.Ext(entry.Name()))] && !seen[current] {
				seen[current] = true
				filenames = append(filenames, current)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(filenames)

	sources := make([]importer.SourceFile, 0, len(filenames))
	for _, filename := range filenames {
		content, err := os.ReadFile(filename)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", filename, err)
		}
		relative, err := filepath.Rel(base, filename)
		if err != nil {
			return nil, err
		}
		sources = append(sources, importer.SourceFile{Path: filepath.ToSlash(relative), Content: string(content)})
	}
	return sources, nil
}

func commonDirectory(paths []string) string {
	if len(paths) == 0 {
		return "."
	}
	common := filepath.Clean(paths[0])
	for _, path := range paths[1:] {
		path = filepath.Clean(path)
		for {
			relative, err := filepath.Rel(common, path)
			if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				break
			}
			parent := filepath.Dir(common)
			if parent == common {
				break
			}
			common = parent
		}
	}
	return common
}

func writeImportedFiles(outDir string, files []importer.GeneratedFile) error {
	for _, file := range files {
		destination := filepath.Join(outDir, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(destination, []byte(file.Content), 0o644); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "wrote %s\n", destination)
	}
	return nil
}

func streamImportedFiles(w io.Writer, files []importer.GeneratedFile) {
	if len(files) == 1 {
		io.WriteString(w, files[0].Content)
		return
	}
	for _, file := range files {
		fmt.Fprintf(w, "# ==== %s ====\n%s\n", file.Path, file.Content)
	}
}
