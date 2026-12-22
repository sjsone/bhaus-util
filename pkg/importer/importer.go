// Package importer turns existing source code into BHaus design documents.
package importer

import (
	"context"
	"fmt"
	"iter"
	"sort"
)

// SourceFile is one source-language input. Path is retained so importers can group files into modules without performing their own filesystem access.
type SourceFile struct {
	Path    string
	Content string
}

// GeneratedFile is one generated BHaus document. Path is relative to the output directory.
type GeneratedFile struct {
	Path    string
	Content string
	Sources map[string]string // declaration name → complete source fingerprint
	Removed []string          // removed declarations reported by the shared output runner
}

// SkippedFile describes an output that an importer deliberately did not generate and gives the user-facing reason.
type SkippedFile struct {
	Path   string
	Reason string
}

// Result contains both generated designs and packages deliberately skipped by the importer.
type Result struct {
	Sources map[string]map[string]string // output path → declaration name → complete source fingerprint
	Files   []GeneratedFile
	Skipped []SkippedFile
}

// Options configures optional importer behavior.
type Options struct {
	IntentResolver       *IntentResolver
	DeclarationSelection map[string]map[string]bool // nil selects all declarations for inference
}

// ResolverFor limits inference to declarations selected by an incremental import.
func (o Options) ResolverFor(path, name string) *IntentResolver {
	if o.DeclarationSelection != nil && !o.DeclarationSelection[path][name] {
		return nil
	}
	return o.IntentResolver
}

// Event contains exactly one file, skip report, or validation-only context file.
// Context files support partial Git output on stdout without inventing unresolved
// references to declarations deliberately omitted from that output.
type Event struct {
	File        *GeneratedFile
	Skipped     *SkippedFile
	ContextFile *GeneratedFile
}

// Collect is the compatibility adapter for callers which need a complete result.
// The CLI consumes Stream directly and does not accumulate generated contents.
func Collect(events iter.Seq2[Event, error]) (Result, error) {
	result := Result{Sources: make(map[string]map[string]string)}
	for event, err := range events {
		if err != nil {
			return Result{}, err
		}
		if event.File != nil {
			result.Files = append(result.Files, *event.File)
			result.Sources[event.File.Path] = event.File.Sources
		}
		if event.Skipped != nil {
			result.Skipped = append(result.Skipped, *event.Skipped)
		}
	}
	return result, nil
}

// WithContext gives this run its own resolver without mutating registry state.
func (o Options) WithContext(ctx context.Context) Options {
	if o.IntentResolver != nil {
		resolver := *o.IntentResolver
		resolver.Context = ctx
		o.IntentResolver = &resolver
	}
	return o
}

// OptionsImporter accepts per-call options without making configuration mutable on the shared importer registry.
type OptionsImporter interface {
	ImportWithOptions(sources []SourceFile, options Options) (Result, error)
}

// Importer converts source-language files into BHaus design documents.
type Importer interface {
	// Language is the lookup key for this importer (for example, "go").
	Language() string
	// Extensions lists the source filename extensions accepted by the importer.
	Extensions() []string
	// Stream indexes source context, then yields one complete output at a time.
	// Returning false from yield stops generation before the next file.
	Stream(context.Context, []SourceFile, Options) iter.Seq2[Event, error]
	// Import collects the stream for compatibility with callers needing a result.
	Import(sources []SourceFile) (Result, error)
}

type registry struct {
	byLang map[string]Importer
}

func newRegistry() *registry {
	return &registry{byLang: make(map[string]Importer)}
}

func (r *registry) register(i Importer) {
	r.byLang[i.Language()] = i
}

func (r *registry) get(language string) (Importer, error) {
	if i, ok := r.byLang[language]; ok {
		return i, nil
	}
	return nil, fmt.Errorf("unknown language %q; available: %v", language, r.available())
}

func (r *registry) available() []string {
	languages := make([]string, 0, len(r.byLang))
	for language := range r.byLang {
		languages = append(languages, language)
	}
	sort.Strings(languages)
	return languages
}

var defaultRegistry = newRegistry()

// Register adds an importer to the default registry. Compiled-in languages call this from init.
func Register(i Importer) { defaultRegistry.register(i) }

// Get resolves a language name to its importer.
func Get(language string) (Importer, error) { return defaultRegistry.get(language) }

// Available returns the registered language names in sorted order.
func Available() []string { return defaultRegistry.available() }
