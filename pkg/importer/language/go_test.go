package language

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

func TestGoImporterExtractsPackageDesign(t *testing.T) {
	source := `package model

import "time"

type Status int

const (
	StatusActive Status = iota
	StatusSuspended
)


// User stores account data.
type User struct {
	// ID uniquely identifies the user.
	ID int64
	Email *string
	Roles []string
	Labels map[string]string
	CreatedAt time.Time
	secret bool
}

// DisplayName returns the user's visible name.
func (u *User) DisplayName(prefix string) string { return prefix }

type Repository interface {
	FindByID(id int64) (*User, error)
	Save(user *User) (bool, error)
}

func NewUser() *User { return &User{} }

// ActiveUsers returns every active user.
func ActiveUsers(users []User) []User { return users }

// NewestUsers returns the newest users.
func NewestUsers(users []User) []User { return users }
`

	result, err := (goImporter{}).Import([]importer.SourceFile{{Path: "model.go", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "model.bhaus" {
		t.Fatalf("files: got %#v, want one model.bhaus", result.Files)
	}
	content := result.Files[0].Content
	wants := []string{
		"VERSION 0.1",
		"# Go enum Status has values: active, suspended.",
		"EXTERN Model/Status",
		"EXTERN Time/Time",
		"CLASS Model/User:",
		"# User stores account data.",
		"# ID uniquely identifies the user.",
		"PUBLIC id: Integer",
		"PUBLIC email: ?String",
		"PUBLIC roles: Array[String]",
		"PUBLIC labels: Array[Model/UserLabelsMapEntry]",
		"PRIVATE secret: Boolean",
		"PUBLIC displayName(prefix: String): String",
		"> return the user's visible name",
		"PROTOCOL Model/Repository:",
		"PUBLIC findById(id: Integer): ?Model/User",
		"PUBLIC save(user: ?Model/User): Boolean",
		"FUNCTION Model/activeUsers(users: Array[Model/User]): Array[Model/User]",
		"FUNCTION Model/newestUsers(users: Array[Model/User]): Array[Model/User]",
	}
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("output does not contain %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "newUser") {
		t.Errorf("constructor should be omitted:\n%s", content)
	}

	parsed, err := parser.Parse("file:///model.bhaus", content)
	if err != nil {
		t.Fatalf("parse generated design: %v", err)
	}
	diagnostics := lint.Check(map[string]*ast.File{parsed.URI: parsed}, parsed.URI)
	for _, diagnostic := range diagnostics {
		if diagnostic.Severity == lint.Error || diagnostic.Rule == "unresolved-ref" || diagnostic.Rule == "naming" || diagnostic.Rule == "structure" {
			t.Errorf("generated design diagnostic: %s: %s", diagnostic.Rule, diagnostic.Message)
		}
	}
}

func TestGoImporterGroupsPackagesAndAddsIncludes(t *testing.T) {
	sources := []importer.SourceFile{
		{Path: "model/user.go", Content: "package model\n\ntype User struct { ID int }\n"},
		{Path: "service/service.go", Content: "package service\n\nimport \"example/model\"\n\ntype Service struct { User model.User }\n"},
	}
	result, err := (goImporter{}).Import(sources)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("got %d files, want 2", len(result.Files))
	}
	if result.Files[0].Path != "model/model.bhaus" || result.Files[1].Path != "service/service.bhaus" {
		t.Fatalf("paths: got %q, %q", result.Files[0].Path, result.Files[1].Path)
	}
	if !strings.Contains(result.Files[1].Content, "INCLUDE ../model/model.bhaus") {
		t.Fatalf("service design lacks model include:\n%s", result.Files[1].Content)
	}
	if !strings.Contains(result.Files[1].Content, "PUBLIC user: Model/User") {
		t.Fatalf("service design lacks qualified user reference:\n%s", result.Files[1].Content)
	}
}

func TestGoImporterDetectsLocalInterfaceImplementation(t *testing.T) {
	source := `package store

type Repository interface { Save(value string) error }
type MemoryRepository struct{}
func (m *MemoryRepository) Save(value string) error { return nil }
`
	result, err := (goImporter{}).Import([]importer.SourceFile{{Path: "store.go", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("got %d files, want one", len(result.Files))
	}
	want := "CLASS Store/MemoryRepository IMPLEMENTS Store/Repository:"
	if !strings.Contains(result.Files[0].Content, want) {
		t.Fatalf("output does not contain %q:\n%s", want, result.Files[0].Content)
	}
}

func TestGoImporterProducesValidNamesAndDropsCollidingStorageFields(t *testing.T) {
	source := `package sample

import tree_sitter "github.com/tree-sitter/go-tree-sitter"

type Cache struct { all []*tree_sitter.Node }
func (c *Cache) All() []*tree_sitter.Node { return c.all }
`
	result, err := (goImporter{}).Import([]importer.SourceFile{{Path: "sample.go", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	content := result.Files[0].Content
	if strings.Contains(content, "PRIVATE all:") {
		t.Fatalf("colliding storage field was retained:\n%s", content)
	}
	if !strings.Contains(content, "EXTERN TreeSitter/Node") {
		t.Fatalf("external package alias was not converted to a BHaus name:\n%s", content)
	}
	parsed, err := parser.Parse("file:///sample.bhaus", content)
	if err != nil {
		t.Fatalf("parse generated design: %v", err)
	}
	for _, diagnostic := range lint.Check(map[string]*ast.File{parsed.URI: parsed}, parsed.URI) {
		if diagnostic.Severity == lint.Error {
			t.Errorf("generated design diagnostic: %s: %s", diagnostic.Rule, diagnostic.Message)
		}
	}
}

func TestGoImporterCombinesExplicitIntentsAndDocComments(t *testing.T) {
	source := `package worker

// Process validates the input. It returns the stored value.
// The storage format is an internal detail.
// > reject an empty input
func Process(input string) string {
	// TODO: persist the validated input
	return input
}
`
	result, err := (goImporter{}).Import([]importer.SourceFile{{Path: "worker.go", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	content := result.Files[0].Content
	wants := []string{
		"> reject an empty input",
		"> persist the validated input",
		"> validate the input",
		"# The storage format is an internal detail",
	}
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("output does not contain %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "> validates") || strings.Contains(content, "> returns") {
		t.Errorf("output contains non-imperative intents:\n%s", content)
	}
}

func TestImperativeIntent(t *testing.T) {
	tests := map[string]string{
		"Lookup returns the value.":                      "return the value",
		"Lookup is the cache key.":                       "return the cache key",
		"Lookup validates the key.":                      "validate the key",
		"Lookup traverses values and calls the visitor.": "traverse values and call the visitor",
		"return the existing value.":                     "return the existing value",
	}
	for input, want := range tests {
		if got := imperativeIntent(input, "Lookup", true); got != want {
			t.Errorf("imperativeIntent(%q) = %q, want %q", input, got, want)
		}
	}
	if got := derivedImperativeIntent("Anonymous parameters are common.", "Lookup", true); got != "" {
		t.Errorf("explanatory comment became intent %q", got)
	}
	if got := derivedImperativeIntent("This is an implementation detail.", "Lookup", true); got != "" {
		t.Errorf("ambiguous explanatory comment became intent %q", got)
	}
	if got := derivedImperativeIntent("Increments the counter.", "increment", false); got != "increment the counter" {
		t.Errorf("verb matching the method name became %q", got)
	}
	if got := derivedImperativeIntent("Returns whether the user has the role.", "hasRole", true); got != "return whether the user has the role" {
		t.Errorf("verb in the object clause was rewritten: %q", got)
	}
}

func TestGoImporterSkipsTestsAndGeneratedFiles(t *testing.T) {
	sources := []importer.SourceFile{
		{Path: "thing_test.go", Content: "package thing\n\ntype TestOnly struct{}\n"},
		{Path: "generated.go", Content: "// Code generated by example. DO NOT EDIT.\npackage thing\n\ntype Generated struct{}\n"},
	}
	result, err := (goImporter{}).Import(sources)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 0 {
		t.Fatalf("got %d files, want none", len(result.Files))
	}
}

func TestGoImporterOnlyChecksGeneratedMarkerInHeader(t *testing.T) {
	content := `package thing

type Thing struct{}

func example() {
	_ = "Code generated"
	_ = "DO NOT EDIT"
}

func TestGoImporterReportsPackageWithNoImportableDeclarations(t *testing.T) {
	source := "package main\n\nfunc main() {}\n"
	result, err := (goImporter{}).Import([]importer.SourceFile{{Path: "cmd/tool/main.go", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 0 {
		t.Fatalf("got %d generated files, want none", len(result.Files))
	}
	if len(result.Skipped) != 1 {
		t.Fatalf("got %#v skipped outputs, want one", result.Skipped)
	}
	if result.Skipped[0].Path != "cmd/tool/main.bhaus" || result.Skipped[0].Reason != "package main has no importable declarations" {
		t.Fatalf("unexpected skip: %#v", result.Skipped[0])
	}
}
`
	result, err := (goImporter{}).Import([]importer.SourceFile{{Path: "thing.go", Content: content}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("got %d files, want one", len(result.Files))
	}
}

func TestGoImporterIsRegistered(t *testing.T) {
	got, err := importer.Get("go")
	if err != nil {
		t.Fatalf("Get(go): %v", err)
	}
	if got.Language() != "go" {
		t.Fatalf("Language: got %q, want go", got.Language())
	}
}
