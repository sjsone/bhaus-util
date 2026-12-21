// Package importer turns existing source code into BHaus design documents.
package importer

import (
	"fmt"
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
	// Import extracts design documents from source files.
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
