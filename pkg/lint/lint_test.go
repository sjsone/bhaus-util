package lint

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

const testURI = "file:///t.bhaus"

// checkSrc parses src as the sole file and runs the engine over it.
func checkSrc(t *testing.T, src string) []Diagnostic {
	t.Helper()
	f, err := parser.Parse(testURI, src)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return Check(map[string]*ast.File{testURI: f}, f.URI)
}

// rulesOf returns the set of rule ids present, for order-independent assertions.
func rulesOf(diags []Diagnostic) map[string]int {
	m := make(map[string]int)
	for _, d := range diags {
		m[d.Rule]++
	}
	return m
}

func firstOfRule(diags []Diagnostic, rule string) (Diagnostic, bool) {
	for _, d := range diags {
		if d.Rule == rule {
			return d, true
		}
	}
	return Diagnostic{}, false
}

func TestCleanFileHasNoDiagnostics(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT Domain/User:\n" +
		"    PUBLIC id: Integer\n" +
		"    PUBLIC name: String\n"
	diags := checkSrc(t, src)
	if len(diags) != 0 {
		t.Fatalf("expected no diagnostics, got %v", diags)
	}
}

func TestBuiltinTypesNeverUnresolved(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT S:\n" +
		"    PUBLIC a: String\n" +
		"    PUBLIC b: Array[Integer]\n" +
		"    PUBLIC c: ?Boolean\n" +
		"    PUBLIC d: Unknown\n"
	if r := rulesOf(checkSrc(t, src))["unresolved-ref"]; r != 0 {
		t.Fatalf("built-in types produced %d unresolved-ref diagnostics", r)
	}
}

func TestUnresolvedReference(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT S:\n" +
		"    PUBLIC x: Missing/Type\n"
	d, ok := firstOfRule(checkSrc(t, src), "unresolved-ref")
	if !ok {
		t.Fatal("expected an unresolved-ref diagnostic")
	}
	if d.Severity != Error {
		t.Fatalf("unresolved-ref severity = %v, want error", d.Severity)
	}
	if !strings.Contains(d.Message, "Missing/Type") {
		t.Fatalf("message %q should name the missing type", d.Message)
	}
}

func TestResolvedReferenceAcrossDecls(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT Account:\n" +
		"    PUBLIC balance: Integer\n" +
		"STRUCT User:\n" +
		"    PUBLIC account: Account\n"
	if r := rulesOf(checkSrc(t, src))["unresolved-ref"]; r != 0 {
		t.Fatalf("a resolvable reference was reported unresolved (%d)", r)
	}
}

func TestDuplicateDeclaration(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT Domain/User:\n" +
		"    PUBLIC id: Integer\n" +
		"STRUCT Domain/User:\n" +
		"    PUBLIC name: String\n"
	diags := checkSrc(t, src)
	if got := rulesOf(diags)["duplicate-decl"]; got != 2 {
		t.Fatalf("duplicate-decl count = %d, want 2 (one per declaration)", got)
	}
	d, _ := firstOfRule(diags, "duplicate-decl")
	if d.Severity != Error || !strings.Contains(d.Message, "Domain/User") {
		t.Fatalf("unexpected duplicate-decl diagnostic: %+v", d)
	}
}

func TestNamingConventions(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT user:\n" + // should be uppercase
		"    PUBLIC id: Integer\n" +
		"FUNCTION Compute():\n" // should be lowercase
	diags := checkSrc(t, src)
	if got := rulesOf(diags)["naming"]; got != 2 {
		t.Fatalf("naming count = %d, want 2; diags=%v", got, diags)
	}
	for _, d := range diags {
		if d.Rule == "naming" && d.Severity != Warning {
			t.Fatalf("naming severity = %v, want warning", d.Severity)
		}
	}
}

func TestNamingIgnoresUnderscoreLeadingNames(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT _Internal:\n" +
		"    PUBLIC id: Integer\n"
	if got := rulesOf(checkSrc(t, src))["naming"]; got != 0 {
		t.Fatalf("underscore-leading name produced %d naming diagnostics", got)
	}
}

func TestUnknownTypeWarns(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT S:\n" +
		"    PUBLIC a: Unknown\n" +
		"    PUBLIC b: Array[Unknown]\n" +
		"    PUBLIC c: String\n"
	diags := checkSrc(t, src)
	if got := rulesOf(diags)["unknown-type"]; got != 2 {
		t.Fatalf("unknown-type count = %d, want 2 (top-level and nested in Array); diags=%v", got, diags)
	}
	d, ok := firstOfRule(diags, "unknown-type")
	if !ok || d.Severity != Warning || !strings.Contains(d.Message, "Unknown") {
		t.Fatalf("expected an 'Unknown' warning, got %+v (ok=%v)", d, ok)
	}
}

func TestFunctionalIntentCount(t *testing.T) {
	intentLines := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			b.WriteString("    > do one step\n")
		}
		return b.String()
	}

	tests := []struct {
		name         string
		count        int
		wantSeverity Severity
		wantMessage  string
		wantAdvice   string
		wantLine     uint32
		wantDiag     bool
	}{
		{name: "below threshold", count: 4},
		{name: "a lot", count: 5, wantSeverity: Warning, wantMessage: "a lot of functional intents (5)", wantAdvice: "function is too large.\nMove some intents into one or more additional functions", wantLine: 1, wantDiag: true},
		{name: "below error threshold", count: 9, wantSeverity: Warning, wantMessage: "a lot of functional intents (9)", wantAdvice: "function is too large.\nMove some intents into one or more additional functions", wantLine: 1, wantDiag: true},
		{name: "too many", count: 10, wantSeverity: Error, wantMessage: "too many functional intents (10)", wantAdvice: "function is too large.\nMove some intents into one or more additional functions", wantLine: 1, wantDiag: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := "VERSION 0.4\nFUNCTION work()\n" + intentLines(tt.count)
			diags := checkSrc(t, src)
			if got := rulesOf(diags)["intent-count"]; got > 1 {
				t.Fatalf("intent-count count = %d, want at most 1", got)
			}
			d, ok := firstOfRule(diags, "intent-count")
			if ok != tt.wantDiag {
				t.Fatalf("intent-count present = %v, want %v; diagnostic=%+v", ok, tt.wantDiag, d)
			}
			if !tt.wantDiag {
				return
			}
			if d.Severity != tt.wantSeverity {
				t.Errorf("severity = %v, want %v", d.Severity, tt.wantSeverity)
			}
			if !strings.Contains(d.Message, tt.wantMessage) {
				t.Errorf("message = '%q' >> want it to contain '%q'", d.Message, tt.wantMessage)
			}
			if !strings.Contains(d.Message, tt.wantAdvice) {
				t.Errorf("message = '%q' >> want it to contain advice '%q'", d.Message, tt.wantAdvice)
			}
			if d.Span.Start.Line != tt.wantLine {
				t.Errorf("diagnostic line = %d >> want %d", d.Span.Start.Line, tt.wantLine)
			}
		})
	}
}

func TestFunctionalIntentCountChecksMethods(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT S:\n" +
		"    PUBLIC work()\n" +
		"        > do step one\n" +
		"        > do step two\n" +
		"        > do step three\n" +
		"        > do step four\n" +
		"        > do step five\n"
	d, ok := firstOfRule(checkSrc(t, src), "intent-count")
	if !ok || d.Severity != Warning || !strings.Contains(d.Message, `method "work"`) ||
		!strings.Contains(d.Message, "method is too large.\nMove some intents into one or more additional methods") {
		t.Fatalf("expected method intent-count warning, got %+v (ok=%v)", d, ok)
	}
}

func TestSyntaxError(t *testing.T) {
	src := "VERSION 0.4\nCLASS @@@ bad!!!\n"
	d, ok := firstOfRule(checkSrc(t, src), "syntax")
	if !ok {
		t.Fatal("expected a syntax diagnostic for malformed input")
	}
	if d.Severity != Error {
		t.Fatalf("syntax severity = %v, want error", d.Severity)
	}
}

func TestStructureMissingVersion(t *testing.T) {
	src := "STRUCT S:\n    PUBLIC id: Integer\n"
	d, ok := firstOfRule(checkSrc(t, src), "structure")
	if !ok || d.Severity != Warning || !strings.Contains(d.Message, "missing VERSION") {
		t.Fatalf("expected 'missing VERSION' warning, got %+v (ok=%v)", d, ok)
	}
}

func TestStructureVersionNotFirst(t *testing.T) {
	src := "STRUCT S:\n    PUBLIC id: Integer\nVERSION 0.4\n"
	d, ok := firstOfRule(checkSrc(t, src), "structure")
	if !ok || !strings.Contains(d.Message, "first declaration") {
		t.Fatalf("expected 'first declaration' warning, got %+v (ok=%v)", d, ok)
	}
}

func TestDiagnosticsSortedByPosition(t *testing.T) {
	src := "VERSION 0.4\n" +
		"STRUCT S:\n" +
		"    PUBLIC a: MissingA\n" +
		"    PUBLIC b: MissingB\n"
	diags := checkSrc(t, src)
	for i := 1; i < len(diags); i++ {
		prev, cur := diags[i-1].Span.Start, diags[i].Span.Start
		if cur.Line < prev.Line || (cur.Line == prev.Line && cur.Column < prev.Column) {
			t.Fatalf("diagnostics not sorted by position: %v", diags)
		}
	}
}

func TestHasError(t *testing.T) {
	if HasError([]Diagnostic{{Severity: Warning}}) {
		t.Fatal("HasError true for warning-only set")
	}
	if !HasError([]Diagnostic{{Severity: Warning}, {Severity: Error}}) {
		t.Fatal("HasError false despite an error")
	}
}

func TestCheckUnknownTargetReturnsNil(t *testing.T) {
	if diags := Check(map[string]*ast.File{}, "file:///nope.bhaus"); diags != nil {
		t.Fatalf("expected nil for unknown target, got %v", diags)
	}
}

func TestIterableReferencesResolve(t *testing.T) {
	for _, tc := range []struct {
		source     string
		unresolved bool
	}{
		{"VERSION 0.4\nEXTERN User\nFUNCTION consume(Iterable[Array[User]])\n", false},
		{"VERSION 0.4\nFUNCTION consume(Iterable[Missing])\n", true},
	} {
		diagnostics := checkSrc(t, tc.source)
		found := false
		for _, d := range diagnostics {
			if d.Rule == "unresolved-ref" {
				found = true
			}
		}
		if found != tc.unresolved {
			t.Fatalf("unexpected reference resolution for %s: %+v", tc.source, diagnostics)
		}
	}
}

func TestEnumContracts(t *testing.T) {
	for _, tc := range []struct {
		name, source, rule string
		present            bool
	}{
		{"enum type", "VERSION 0.4\nENUM Status: CASE pending CASE complete\nSTRUCT Order: PUBLIC status: ?Status\n", "unresolved-ref", false},
		{"duplicate case", "VERSION 0.4\nENUM Status: CASE pending CASE pending\n", "duplicate-decl", true},
		{"distinct owners", "VERSION 0.4\nENUM First: CASE pending\nENUM Second: CASE pending\n", "duplicate-decl", false},
		{"case is not type", "VERSION 0.4\nENUM Status: CASE pending\nSTRUCT Order: PUBLIC value: Status/pending\n", "invalid-type-target", true},
		{"case casing", "VERSION 0.4\nENUM Status: CASE Pending\n", "naming", true},
		{"old version", "VERSION 0.1\nSTRUCT Order:\n", "version", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ds := checkSrc(t, tc.source)
			found := false
			for _, d := range ds {
				if d.Rule == tc.rule {
					found = true
				}
			}
			if found != tc.present {
				t.Fatalf("rule %s expected %v: %+v", tc.rule, tc.present, ds)
			}
		})
	}
}
