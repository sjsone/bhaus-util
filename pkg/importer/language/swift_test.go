package language

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

func TestSwiftImporterExtractsDesign(t *testing.T) {
	source := `import Foundation

/// User stores account data.
public struct User: Identifiable, Codable {
    /// ID uniquely identifies the user.
    public let id: UUID
    public var name: String
    public var email: String?
    public let roles: [String]
    private var metadata: [String: String]

    public init(id: UUID) {
        self.id = id
        self.name = ""
        self.email = nil
        self.roles = []
        self.metadata = [:]
    }

    /// Adds the role when it is not already present.
    public mutating func addRole(_ role: String) {
        // TODO: reject duplicate roles
    }

    /// Returns whether the user has the given role.
    public func hasRole(_ role: String) -> Bool { true }
}

public protocol UserRepository: Sendable {
    func find(by id: UUID) async throws -> User?
    func save(_ user: User) async -> Bool
}

public enum Status {
    case active
    case failed(message: String)
}
`
	result, err := (swiftImporter{}).Import([]importer.SourceFile{{Path: "User.swift", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "user.bhaus" {
		t.Fatalf("files: got %#v, want one user.bhaus", result.Files)
	}
	content := result.Files[0].Content
	wants := []string{
		"VERSION 0.4",
		"# Apple framework type UUID is defined outside this design.",
		"EXTERN UUID",
		"# Swift enum Status has cases: active, failed(message: String).",
		"EXTERN Status",
		"STRUCT User:",
		"# User stores account data.",
		"PUBLIC id: UUID",
		"PUBLIC email: ?String",
		"PUBLIC roles: Array[String]",
		"PRIVATE metadata: Array[UserMetadataMapEntry]",
		"PUBLIC addRole(String)",
		"> reject duplicate roles",
		"> add the role when it is not already present",
		"PUBLIC hasRole(String): Boolean",
		"> return whether the user has the given role",
		"PROTOCOL UserRepository:",
		"PUBLIC find(by: UUID): ?User",
		"PUBLIC save(User): Boolean",
	}
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("output does not contain %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "Identifiable") || strings.Contains(content, "Codable") || strings.Contains(content, "Sendable") {
		t.Errorf("framework conformances should be omitted:\n%s", content)
	}
	assertValidSwiftDesign(t, "user.bhaus", content)
	assertValidSwiftResult(t, result)
}

func TestSwiftImporterHandlesSwiftUIAndExtensions(t *testing.T) {
	sources := []importer.SourceFile{
		{Path: "Model.swift", Content: `import Foundation
final class CounterModel: ObservableObject {
    @Published private(set) var count: Int = 0
}
`},
		{Path: "ContentView.swift", Content: `import SwiftUI
struct ContentView: View {
    @ObservedObject var model: CounterModel
    @State private var title = "Counter"

    var body: some View {
        Text(title)
    }
}

extension CounterModel {
    /// Increments the counter.
    func increment() { count += 1 }
}
`},
	}
	result, err := (swiftImporter{}).Import(sources)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("got %d files, want 2: %#v", len(result.Files), result)
	}
	byPath := make(map[string]string)
	for _, file := range result.Files {
		byPath[file.Path] = file.Content
	}
	view := byPath["contentView.bhaus"]
	model := byPath["model.bhaus"]
	for _, want := range []string{"STRUCT ContentView:", "PUBLIC model: CounterModel", "PRIVATE title: String", "PUBLIC body: View", "INCLUDE model.bhaus"} {
		if !strings.Contains(view, want) {
			t.Errorf("view output does not contain %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "IMPLEMENTS View") {
		t.Errorf("SwiftUI View conformance should be omitted:\n%s", view)
	}
	for _, want := range []string{"CLASS CounterModel:", "PUBLIC count: Integer", "PUBLIC increment()", "> increment the counter"} {
		if !strings.Contains(model, want) {
			t.Errorf("model output does not contain %q:\n%s", want, model)
		}
	}
	assertValidSwiftDesign(t, "model.bhaus", model)
	assertValidSwiftResult(t, result)
}

func TestSwiftImporterAddsCrossFileIncludesAndModulePrefixes(t *testing.T) {
	sources := []importer.SourceFile{
		{Path: "Sources/Core/User.swift", Content: "public struct User { public let id: UUID }\n"},
		{Path: "Sources/App/Session.swift", Content: "import Core\npublic final class Session { public let user: User }\n"},
	}
	result, err := (swiftImporter{}).Import(sources)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("got %d files, want 2", len(result.Files))
	}
	byPath := make(map[string]string)
	for _, file := range result.Files {
		byPath[file.Path] = file.Content
	}
	session := byPath["Sources/App/session.bhaus"]
	if !strings.Contains(session, "INCLUDE ../Core/user.bhaus") || !strings.Contains(session, "PUBLIC user: Core/User") || !strings.Contains(session, "CLASS App/Session:") {
		t.Fatalf("unexpected multi-module output:\n%s", session)
	}
	assertValidSwiftResult(t, result)
}

func TestSwiftImporterPreservesDomainConformanceInheritanceAndOverride(t *testing.T) {
	source := `protocol Persisting {
    func transform<T>(_ value: T) -> T where T: Equatable
    func save() -> Bool
}

struct Draft: Persisting {
    func transform<T>(_ value: T) -> T where T: Equatable { value }
    func save() -> Bool { true }
}

class BaseController {
    func refresh() {}
}

final class Controller: BaseController {
    override func refresh() {}
}
`
	result, err := (swiftImporter{}).Import([]importer.SourceFile{{Path: "Types.swift", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	content := result.Files[0].Content
	for _, want := range []string{
		"PROTOCOL Persisting:",
		"PUBLIC transform(T): T",
		"PUBLIC save(): Boolean",
		"CLASS Draft IMPLEMENTS Persisting:",
		"CLASS Controller EXTENDS BaseController:",
		"OVERRIDE PUBLIC refresh()",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("output does not contain %q:\n%s", want, content)
		}
	}
	if strings.Count(content, "PUBLIC transform(T): T") != 2 {
		t.Errorf("protocol and implementation must both retain the generic signature:\n%s", content)
	}
	assertValidSwiftDesign(t, "types.bhaus", content)
	assertValidSwiftResult(t, result)
}

func TestSwiftImporterSkipsTestsGeneratedAndEmptyFiles(t *testing.T) {
	result, err := (swiftImporter{}).Import([]importer.SourceFile{
		{Path: "FeatureTests.swift", Content: "struct TestOnly {}\n"},
		{Path: "Generated.swift", Content: "// Generated. DO NOT EDIT.\nstruct Generated {}\n"},
		{Path: "Empty.swift", Content: "import Foundation\n"},
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 0 {
		t.Fatalf("got generated files: %#v", result.Files)
	}
	if len(result.Skipped) != 1 || result.Skipped[0].Path != "empty.bhaus" {
		t.Fatalf("unexpected skipped files: %#v", result.Skipped)
	}
}

func TestSwiftImporterReportsMalformedSource(t *testing.T) {
	_, err := (swiftImporter{}).Import([]importer.SourceFile{{Path: "Broken.swift", Content: "struct Broken {\n"}})
	if err == nil || !strings.Contains(err.Error(), "parsing Broken.swift: unclosed \"{\"") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestSwiftImporterIsRegistered(t *testing.T) {
	got, err := importer.Get("swift")
	if err != nil {
		t.Fatalf("Get(swift): %v", err)
	}
	if got.Language() != "swift" {
		t.Fatalf("Language: got %q, want swift", got.Language())
	}
}

func assertValidSwiftDesign(t *testing.T, name, content string) {
	t.Helper()
	parsed, err := parser.Parse("file:///"+name, content)
	if err != nil {
		t.Fatalf("parse generated design: %v\n%s", err, content)
	}
	for _, diagnostic := range lint.Check(map[string]*ast.File{parsed.URI: parsed}, parsed.URI) {
		if diagnostic.Severity == lint.Error || diagnostic.Rule == "naming" || diagnostic.Rule == "structure" {
			t.Errorf("generated design diagnostic: %s: %s\n%s", diagnostic.Rule, diagnostic.Message, content)
		}
	}
}

func assertValidSwiftResult(t *testing.T, result importer.Result) {
	t.Helper()
	root := t.TempDir()
	for _, generated := range result.Files {
		path := filepath.Join(root, filepath.FromSlash(generated.Path))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(generated.Content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, generated := range result.Files {
		path := filepath.Join(root, filepath.FromSlash(generated.Path))
		files, uri, err := lint.Load(path)
		if err != nil {
			t.Fatalf("load generated design %s: %v", generated.Path, err)
		}
		for _, diagnostic := range lint.Check(files, uri) {
			if diagnostic.Severity == lint.Error || diagnostic.Rule == "naming" || diagnostic.Rule == "structure" {
				t.Errorf("generated design %s diagnostic: %s: %s", generated.Path, diagnostic.Rule, diagnostic.Message)
			}
		}
	}
}
