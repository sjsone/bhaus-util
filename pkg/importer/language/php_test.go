package language

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/importer"
	"github.com/sjsone/bhaus-util/pkg/inference"
	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

func TestPHPInferencePreservesOriginalBody(t *testing.T) {
	bodies := []string{
		"\n        return str_starts_with(FLOW_VERSION_BRANCH, '8.');\n    ",
		"\n        // Keep spaces in literals: café\n        $response = new Response($request->id);\n        return $response->result(new Result('hello world'));\n    ",
		"\n        return <<<TEXT\nhello world\nTEXT;\n    ",
	}
	var received []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []inference.Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode inference request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(request.Messages) != 2 {
			t.Errorf("expected two messages, got %d", len(request.Messages))
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received = append(received, request.Messages[1].Content)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"[\"return the result\"]"}}]}`))
	}))
	defer server.Close()
	source := "<?php\nabstract class Example {\n"
	for i, body := range bodies {
		source += "public function method" + string(rune('A'+i)) + "() {" + body + "}\n"
	}
	source += "public function emptyBody() {}\nabstract public function noBody();\n}"
	result, err := (phpImporter{}).ImportWithOptions([]importer.SourceFile{{Path: "Example.php", Content: source}}, importer.Options{
		IntentResolver: &importer.IntentResolver{ClientConfiguration: inference.ClientConfiguration{BaseURL: server.URL, Model: "test-model"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(received) != len(bodies) {
		t.Fatalf("got %d inference requests, want %d", len(received), len(bodies))
	}
	for i, body := range bodies {
		if received[i] != body {
			t.Errorf("body %d changed:\ngot  %q\nwant %q", i, received[i], body)
		}
	}
	if len(result.Files) != 1 || strings.Count(result.Files[0].Content, "> return the result") != len(bodies) {
		t.Fatalf("inferred intents missing from output: %+v", result.Files)
	}
}

func TestPHPImporterExtractsPHP8Design(t *testing.T) {
	source := `<?php
namespace App\Domain\User;

use App\Domain\User\ValueObject\UserId;
use DateTimeImmutable as ClockTime;

/** User stores account data. */
final class User implements AccountHolder
{
    /** ID uniquely identifies the user. */
    private UserId $id;
    private string $name;
    /** @var string[] */
    private array $roles = [];
    private ?string $email = null;
    protected ClockTime $createdAt;

    public function __construct(UserId $id, string $name) { $this->id = $id; $this->name = $name; }

    /** Adds the given role when it is not already present. */
    public function addRole(string $role): void {
        if (in_array($role, $this->roles, true)) { return; }
        $this->roles[] = $role;
    }

    /** Returns whether the user has the given role. */
    public function hasRole(string $role): bool { return in_array($role, $this->roles, true); }

    /** Creates a user with the given ID. */
    public static function create(UserId $id): self { return new self($id, ""); }
}

interface AccountHolder { public function hasRole(string $role): bool; }

enum Status: string { case Active = 'active'; case Suspended = 'suspended'; }
`
	result, err := (phpImporter{}).Import([]importer.SourceFile{{Path: "src/Domain/User/User.php", Content: source}})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].Path != "src/Domain/User/user.bhaus" {
		t.Fatalf("files: %#v", result.Files)
	}
	content := result.Files[0].Content
	for _, want := range []string{
		"VERSION 0.4",
		"# PHP type App\\Domain\\User\\ValueObject\\UserId is defined outside this design.",
		"EXTERN Domain/User/ValueObject/UserId",
		"EXTERN DateTimeImmutable",
		"# PHP enum Status has cases: active, suspended.",
		"EXTERN Domain/User/Status",
		"CLASS Domain/User/User IMPLEMENTS Domain/User/AccountHolder:",
		"# User stores account data",
		"PRIVATE id: Domain/User/ValueObject/UserId",
		"PRIVATE roles: Array[String]",
		"PRIVATE email: ?String",
		"PROTECTED createdAt: DateTimeImmutable",
		"PUBLIC addRole(role: String)",
		"> add the given role when it is not already present",
		"PUBLIC hasRole(role: String): Boolean",
		"> return whether the user has the given role",
		"PROTOCOL Domain/User/AccountHolder:",
		"FUNCTION Domain/User/User/create(id: Domain/User/ValueObject/UserId): Domain/User/User",
		"# static\nFUNCTION Domain/User/User/create",
		"> create a user with the given ID",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("output does not contain %q:\n%s", want, content)
		}
	}
	if strings.Contains(content, "__construct") {
		t.Errorf("constructor should be omitted:\n%s", content)
	}
	assertValidPHPDesign(t, "user.bhaus", content)
}

func TestPHPImporterResolvesIncludesPromotionUnionAndFunctions(t *testing.T) {
	sources := []importer.SourceFile{
		{Path: "src/Domain/User.php", Content: `<?php
namespace App\Domain;
final readonly class User { public function __construct(public int $id, public string $name) {} }
`},
		{Path: "src/Application/UserService.php", Content: `<?php
namespace App\Application;
use App\Domain\User;
class UserService {
    /** @param User|null $user */
    public function display(?User $user): string|false { return $user?->name ?? false; }
}
function active(User $user): bool { return true; }
`},
	}
	result, err := (phpImporter{}).Import(sources)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("files: %#v", result.Files)
	}
	byPath := map[string]string{}
	for _, file := range result.Files {
		byPath[file.Path] = file.Content
	}
	user := byPath["src/Domain/user.bhaus"]
	service := byPath["src/Application/userService.bhaus"]
	for _, want := range []string{"CLASS Domain/User:", "PUBLIC id: Integer", "PUBLIC name: String"} {
		if !strings.Contains(user, want) {
			t.Errorf("user output lacks %q:\n%s", want, user)
		}
	}
	for _, want := range []string{
		"INCLUDE ../Domain/user.bhaus",
		"CLASS Application/UserService:",
		"PUBLIC display(user: ?Domain/User): String | Boolean",
		"FUNCTION Application/active(user: Domain/User): Boolean",
	} {
		if !strings.Contains(service, want) {
			t.Errorf("service output lacks %q:\n%s", want, service)
		}
	}
	assertValidPHPResult(t, result)
}

func TestPHPImporterUsesDocblocksGroupedImportsAndSingleExternOwner(t *testing.T) {
	sources := []importer.SourceFile{
		{Path: "src/One.php", Content: `<?php
namespace App\Feature;
use Vendor\Package\{Thing, Other as Alias};
class One {
    /** @var Thing[] */
    public array $things = [];
    /**
     * @param Alias $value
     * @return Thing
     */
    public function convert($value) { return new Thing(); }
    public \DateTimeImmutable $createdAt;
}
`},
		{Path: "src/Two.php", Content: `<?php
namespace App\Feature;
class Two { public \DateTimeImmutable $createdAt; }
function inspect($value): void {}
`},
	}
	result, err := (phpImporter{}).Import(sources)
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	byPath := map[string]string{}
	for _, file := range result.Files {
		byPath[file.Path] = file.Content
	}
	one := byPath["src/one.bhaus"]
	two := byPath["src/two.bhaus"]
	for _, want := range []string{
		"PUBLIC things: Array[Vendor/Package/Thing]",
		"PUBLIC convert(value: Vendor/Package/Other): Vendor/Package/Thing",
		"EXTERN DateTimeImmutable",
	} {
		if !strings.Contains(one, want) {
			t.Errorf("one output lacks %q:\n%s", want, one)
		}
	}
	if !strings.Contains(two, "INCLUDE one.bhaus") || strings.Contains(two, "EXTERN DateTimeImmutable") {
		t.Errorf("shared external type should have one owner:\n%s", two)
	}
	if !strings.Contains(two, "FUNCTION Feature/inspect(value: PHP/Value)") {
		t.Errorf("untyped parameter should receive a resolvable external type:\n%s", two)
	}
	assertValidPHPResult(t, result)
}

func TestPHPImporterSkipsTestsGeneratedAndEmptyFiles(t *testing.T) {
	result, err := (phpImporter{}).Import([]importer.SourceFile{
		{Path: "tests/UserTest.php", Content: "<?php class UserTest {}"},
		{Path: "Generated.php", Content: "<?php // Code generated. DO NOT EDIT.\nclass Generated {}"},
		{Path: "Empty.php", Content: "<?php declare(strict_types=1);"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != 0 || len(result.Skipped) != 1 || result.Skipped[0].Path != "empty.bhaus" {
		t.Fatalf("unexpected result: %#v", result)
	}
}

func TestPHPImporterReportsMalformedSource(t *testing.T) {
	_, err := (phpImporter{}).Import([]importer.SourceFile{{Path: "Broken.php", Content: "<?php class Broken {"}})
	if err == nil || !strings.Contains(err.Error(), `parsing Broken.php: unclosed "{"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestPHPImporterIsRegistered(t *testing.T) {
	got, err := importer.Get("php")
	if err != nil || got.Language() != "php" {
		t.Fatalf("Get(php): %v, %#v", err, got)
	}
}

func TestPHPOutputPathPreservesAcronyms(t *testing.T) {
	if got, want := phpOutputPath("Classes/Controller/A2AController.php"), "Classes/Controller/a2AController.bhaus"; got != want {
		t.Fatalf("phpOutputPath: got %q, want %q", got, want)
	}
	if got, want := phpOutputPath("Classes/AnalysisFeatureSet/AuditSEOTool.php"), "Classes/AnalysisFeatureSet/auditSEOTool.bhaus"; got != want {
		t.Fatalf("phpOutputPath: got %q, want %q", got, want)
	}
}

func assertValidPHPDesign(t *testing.T, name, content string) {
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

func assertValidPHPResult(t *testing.T, result importer.Result) {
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
