package format_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/format"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

func parse(t *testing.T, content string) *ast.File {
	t.Helper()
	file, err := parser.Parse("test.bhaus", content)
	if err != nil {
		t.Fatal(err)
	}
	if len(file.Errors) > 0 {
		t.Fatalf("parse errors: %+v\n%s", file.Errors, content)
	}
	return file
}

func roundTrip(t *testing.T, file *ast.File) string {
	t.Helper()
	before, _ := json.Marshal(file)
	content, err := format.File(file)
	if err != nil {
		t.Fatal(err)
	}
	unchanged, _ := json.Marshal(file)
	if string(before) != string(unchanged) {
		t.Fatal("formatting mutated the AST")
	}
	reparsed := parse(t, string(content))
	after, _ := json.Marshal(reparsed)
	if string(before) != string(after) {
		t.Fatalf("AST changed across round trip:\nbefore: %s\nafter:  %s\noutput:\n%s", before, after, content)
	}
	again, err := format.File(reparsed)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(content) {
		t.Fatalf("formatting is not idempotent:\nfirst:\n%s\nsecond:\n%s", content, again)
	}
	return string(content)
}

func TestCanonicalLayout(t *testing.T) {
	file := parse(t, "VERSION 0.4 INCLUDE types.bhaus\nCLASS Example: PUBLIC name:String PRIVATE run(x : Array[ ?Integer ],String):Boolean\n> do the work\nFUNCTION done()")
	got := roundTrip(t, file)
	want := `VERSION 0.4
INCLUDE types.bhaus

CLASS Example:
    PUBLIC name: String
    PRIVATE run(x: Array[?Integer], String): Boolean
        > do the work

FUNCTION done()
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestAllLanguageForms(t *testing.T) {
	file := parse(t, `# Header
VERSION 0.4
INCLUDE ../types/*.bhaus
EXTERN Domain/Base
EXTERN External

PROTOCOL Domain/Readable:
    PUBLIC value: String
    PUBLIC read(key: String, Integer): ?External
        > return the matching value

STRUCT Domain/Record:
    PUBLIC first: Character
    PUBLIC second: Character
    PUBLIC intValue: Integer
    PUBLIC uintValue: UnsignedInteger
    PUBLIC unsigned: UnsignedInteger
    PUBLIC floatValue: Float
    PUBLIC ufloatValue: UnsignedFloat
    PUBLIC unsignedFloat: UnsignedFloat
    PUBLIC boolValue: Boolean
    PUBLIC unknown: Unknown
    PUBLIC flags: Bits<8>
    PUBLIC nested: Array[Array[?External]]
    PUBLIC choice: String | Array[Bits<16>]
    PUBLIC optional: ?String | Integer

CLASS Domain/Reader EXTENDS Domain/Base IMPLEMENTS Domain/Readable, External:
    PROTECTED count: Integer
    OVERRIDE PUBLIC read(key: String, Integer): ?External
        # A body comment
        > return the matching value
        > return null when no match exists
    PRIVATE reset()

FUNCTION Domain/compute(Array[String | Integer]): Boolean
    > return whether all values are valid

SYSTEM Mail "Mail backend":
    CONNECTION => Web.Api
    CONTAINER Worker "Worker":
        CONNECTION => Web.Api
        COMPONENT Queue "Queue":
            CONNECTION => Web.Api
        COMPONENT Sender:
    CONTAINER Storage:

SYSTEM Web:
    CONTAINER Api:

CONNECTION Mail.Worker -> Mail.Storage
CONNECTION Web.Api <-> Mail.Worker
CONNECTION Mail.Storage => Web.Api
# Footer
`)
	roundTrip(t, file)
}

func TestComments(t *testing.T) {
	for name, source := range map[string]string{
		"only comments":  "# first\n#\n# last\n",
		"comment blocks": "# first block\n\n# second block\n",
		"empty":          "",
		"inline": `VERSION 0.4 # version
# Class docs
CLASS Example # name
:
    # Field docs
    PUBLIC field: String # trailing field
    # Method docs
    PUBLIC run(
        # Parameter docs
        x: String): Boolean
        # Intent docs
        > return true
        # Between intents
        > record completion
# End
`,
		"C4": `SYSTEM One:
    # First container
    CONTAINER First:
        # First component
        COMPONENT Item:
    # Second container
    CONTAINER Second:
        # Shorthand
        CONNECTION => One.First
# Connection docs
CONNECTION One.First -> One.Second
`,
	} {
		t.Run(name, func(t *testing.T) { roundTrip(t, parse(t, source)) })
	}
}

func TestRepositoryExamples(t *testing.T) {
	paths, err := filepath.Glob("../../../bhaus/examples/*.bhaus")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Skip("optional sibling bhaus examples checkout is not present")
	}
	for _, path := range paths {
		t.Run(filepath.Base(path), func(t *testing.T) {
			content, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			roundTrip(t, parse(t, string(content)))
		})
	}
}

func TestNewNodes(t *testing.T) {
	file := parse(t, "CLASS Example:\n    PUBLIC run()\n")
	method := file.Decls[0].(*ast.ClassDecl).Members[0].(*ast.MethodMember)
	method.Intents = []*ast.FunctionalIntent{{Text: "perform the operation"}, {Text: "record completion"}}
	content, err := format.File(file)
	if err != nil {
		t.Fatal(err)
	}
	reparsed := parse(t, string(content))
	intents := reparsed.Decls[0].(*ast.ClassDecl).Members[0].(*ast.MethodMember).Intents
	if len(intents) != 2 || intents[1].Text != "record completion" {
		t.Fatalf("unexpected intents: %+v", intents)
	}
	// Unpositioned C4 connections must stay attached to their intended parent.
	system := &ast.SystemDecl{
		Name: &ast.Ident{Name: "New"},
		Containers: []*ast.ContainerDecl{{Name: &ast.Ident{Name: "Child"},
			Components:  []*ast.ComponentDecl{{Name: &ast.Ident{Name: "Leaf"}}},
			Connections: []*ast.ConnectionShorthand{{Target: &ast.C4Path{Segments: []*ast.Ident{{Name: "New"}}}}},
		}},
		Connections: []*ast.ConnectionShorthand{{Target: &ast.C4Path{Segments: []*ast.Ident{{Name: "New"}}}}},
	}
	file.Decls = append(file.Decls, system)
	content, err = format.File(file)
	if err != nil {
		t.Fatal(err)
	}
	reparsed = parse(t, string(content))
	got := reparsed.Decls[1].(*ast.SystemDecl)
	if len(got.Connections) != 1 || len(got.Containers[0].Connections) != 1 || len(got.Containers[0].Components[0].Connections) != 0 {
		t.Fatalf("C4 connection ownership changed:\n%s", content)
	}
}

func TestRejectInvalidAST(t *testing.T) {
	for name, mutate := range map[string]func(*ast.File){
		"syntax errors":   func(f *ast.File) { f.Errors = []ast.SyntaxError{{Message: "broken"}} },
		"nil declaration": func(f *ast.File) { f.Decls = append(f.Decls, (*ast.ClassDecl)(nil)) },
		"nil name":        func(f *ast.File) { f.Decls[0].(*ast.ClassDecl).Name = nil },
		"missing type": func(f *ast.File) {
			f.Decls[0].(*ast.ClassDecl).Members[0].(*ast.PropertyMember).Type = nil
		},
		"invalid visibility": func(f *ast.File) {
			f.Decls[0].(*ast.ClassDecl).Members[0].(*ast.PropertyMember).Vis = 99
		},
		"multiline intent": func(f *ast.File) {
			f.Decls = append(f.Decls, &ast.FunctionDecl{Name: &ast.QualifiedName{Segments: []*ast.Ident{{Name: "run"}}}, Intents: []*ast.FunctionalIntent{{Text: "do work\nCLASS Injected:"}}})
		},
		"empty intent": func(f *ast.File) {
			f.Decls = append(f.Decls, &ast.FunctionDecl{Name: &ast.QualifiedName{Segments: []*ast.Ident{{Name: "run"}}}, Intents: []*ast.FunctionalIntent{{Text: " "}}})
		},
		"multiline comment": func(f *ast.File) { f.Comments = append(f.Comments, &ast.Comment{Text: "one\ntwo"}) },
		"nil comment":       func(f *ast.File) { f.Comments = append(f.Comments, nil) },
		"injected name": func(f *ast.File) {
			f.Decls[0].(*ast.ClassDecl).Name.Segments[0].Name = "Example:\nCLASS Injected"
		},
		"injected version": func(f *ast.File) {
			f.Decls = append(f.Decls, &ast.VersionDecl{Version: "0.1 EXTERN Injected"})
		},
		"injected include": func(f *ast.File) {
			f.Decls = append(f.Decls, &ast.IncludeDecl{Pattern: "types.bhaus EXTERN Injected"})
		},
		"injected type": func(f *ast.File) {
			f.Decls[0].(*ast.ClassDecl).Members[0].(*ast.PropertyMember).Type = &ast.SimpleType{Name: "String EXTERN Injected"}
		},
		"quoted description": func(f *ast.File) {
			f.Decls = append(f.Decls, &ast.SystemDecl{Name: &ast.Ident{Name: "App"}, Description: "bad\" label"})
		},
		"unrepresentable union": func(f *ast.File) {
			f.Decls[0].(*ast.ClassDecl).Members[0].(*ast.PropertyMember).Type = &ast.UnionType{
				Left: &ast.OptionalType{Inner: &ast.SimpleType{Name: "String"}}, Right: &ast.SimpleType{Name: "Integer"},
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			file := parse(t, "CLASS Example:\n    PUBLIC name: String\n")
			mutate(file)
			if content, err := format.File(file); err == nil {
				t.Fatalf("expected error, got:\n%s", content)
			}
		})
	}
	if _, err := format.File(nil); err == nil {
		t.Fatal("nil file accepted")
	}
}

func FuzzFile(f *testing.F) {
	for _, source := range []string{
		"VERSION 0.4\nCLASS Example:\n    PUBLIC run(x: String): Boolean\n        > return true\n",
		"# header\nFUNCTION run(Array[?String | Integer])\n# body\n> do work\n",
		"SYSTEM App:\nCONNECTION => App.Db\nCONTAINER Db:\nCOMPONENT Query:\nCONNECTION => App.Db\n",
		"CLASS Example # name\n:\nPUBLIC field: Array[# element\nString]\n",
		"VERSION 0.4\nINCLUDE ../types/*.bhaus\nEXTERN External\n",
	} {
		f.Add(source)
	}
	f.Fuzz(func(t *testing.T, source string) {
		if !utf8.ValidString(source) {
			t.Skip()
		}
		file, err := parser.Parse("test.bhaus", source)
		if err != nil || len(file.Errors) > 0 {
			t.Skip()
		}
		// The grammar accepts empty intents and CR characters in free text; the editing API deliberately rejects those malformed text values.
		validText := true
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.FunctionalIntent:
				validText = validText && n.Text != "" && !strings.ContainsAny(n.Text, "\r\n")
			case *ast.Comment:
				validText = validText && !strings.ContainsAny(n.Text, "\r\n")
			}
			return validText
		})
		if !validText {
			t.Skip()
		}
		roundTrip(t, file)
	})
}

func TestDoesNotMutateSourceSpans(t *testing.T) {
	file := parse(t, "CLASS Example:\n PUBLIC run()\n > do work\n")
	var spans []ast.Span
	ast.Inspect(file, func(n ast.Node) bool { spans = append(spans, ast.SpanOf(n)); return true })
	_, err := format.File(file)
	if err != nil {
		t.Fatal(err)
	}
	var after []ast.Span
	ast.Inspect(file, func(n ast.Node) bool { after = append(after, ast.SpanOf(n)); return true })
	if !reflect.DeepEqual(spans, after) {
		t.Fatal("formatter changed source spans")
	}
	if !strings.Contains(roundTrip(t, file), "    PUBLIC run()\n        > do work\n") {
		t.Fatal("expected canonical indentation")
	}
}

func TestIterableRoundTrip(t *testing.T) {
	file := parse(t, "VERSION 0.4\nEXTERN User\nFUNCTION consume(values: ?Iterable[Array[User]]): Iterable[String] | Integer\n")
	output, err := format.File(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(output), "?Iterable[Array[User]]") || !strings.Contains(string(output), "Iterable[String] | Integer") {
		t.Fatalf("iterable changed: %s", output)
	}
	parse(t, string(output))
}

func TestEnumRoundTrip(t *testing.T) {
	source := "VERSION 0.4\n\nENUM Domain/Status:\n    # Awaiting approval.\n    CASE pending\n    CASE complete\n"
	output, err := format.File(parse(t, source))
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != source {
		t.Fatalf("enum changed:\n%s", output)
	}
	parse(t, string(output))
}
