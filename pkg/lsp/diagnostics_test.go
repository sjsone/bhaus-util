package lsp

import (
	"testing"

	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

func TestRefreshPublishesEveryTargetInCLIDiagnosticOrder(t *testing.T) {
	h := NewHandler()
	defer h.Cache.Close()
	didOpen(t, h, "file:///c.bhaus", "VERSION 0.4\nEXTERN Existing\n")
	didOpen(t, h, "file:///b.bhaus", "VERSION 0.4\nSTRUCT Model:\n    PUBLIC value: Missing\n")
	didOpen(t, h, "file:///a.bhaus", "VERSION 0.4\nSTRUCT Other:\n    PUBLIC value: Unknown\n    PUBLIC another: Missing\n")
	targets := []string{"file:///a.bhaus", "file:///b.bhaus", "file:///c.bhaus"}
	want := make(map[string][]lint.Diagnostic)
	for _, d := range lint.CheckFiles(h.Files, targets) {
		want[d.URI] = append(want[d.URI], d)
	}
	var publications []protocol.PublishDiagnosticsParams
	h.refreshFiles(&glsp.Context{Notify: func(_ string, params any) {
		publications = append(publications, params.(protocol.PublishDiagnosticsParams))
	}})
	if len(publications) != len(targets) {
		t.Fatalf("got %d publications, want %d", len(publications), len(targets))
	}
	for i, p := range publications {
		if p.URI != targets[i] || p.Diagnostics == nil {
			t.Fatalf("missing target or empty array: %+v", p)
		}
		if len(p.Diagnostics) != len(want[p.URI]) {
			t.Fatalf("%s: diagnostics %+v, want %+v", p.URI, p.Diagnostics, want[p.URI])
		}
		for j, got := range p.Diagnostics {
			expected := want[p.URI][j]
			severity := protocol.DiagnosticSeverityError
			if expected.Severity == lint.Warning {
				severity = protocol.DiagnosticSeverityWarning
			}
			if got.Message != expected.Message || got.Code == nil || got.Code.Value != expected.Rule || got.Range != spanToRange(expected.Span) || got.Severity == nil || *got.Severity != severity {
				t.Errorf("%s diagnostic %d: %+v, want %+v", p.URI, j, got, expected)
			}
		}
	}
}

// capturePublish returns a glsp.Context whose Notify records the diagnostics of the last textDocument/publishDiagnostics notification into *out.
func capturePublish(out *[]protocol.Diagnostic) *glsp.Context {
	return &glsp.Context{
		Notify: func(method string, params any) {
			if method != protocol.ServerTextDocumentPublishDiagnostics {
				return
			}
			if p, ok := params.(protocol.PublishDiagnosticsParams); ok {
				*out = p.Diagnostics
			}
		},
	}
}

func TestDidOpenPublishesUnresolvedRef(t *testing.T) {
	h := NewHandler()
	var got []protocol.Diagnostic
	ctx := capturePublish(&got)

	uri := "file:///m.bhaus"
	src := "VERSION 0.4\nSTRUCT S:\n    PUBLIC x: Missing/Type\n"
	if err := h.TextDocumentDidOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: protocol.DocumentUri(uri), Text: src},
	}); err != nil {
		t.Fatalf("didOpen: %v", err)
	}

	var found bool
	for _, d := range got {
		if d.Code != nil && d.Code.Value == "unresolved-ref" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected an unresolved-ref diagnostic, got %+v", got)
	}
}

func TestDidOpenPublishesUnknownTypeWarning(t *testing.T) {
	h := NewHandler()
	var got []protocol.Diagnostic
	ctx := capturePublish(&got)

	uri := "file:///m.bhaus"
	src := "VERSION 0.4\nSTRUCT S:\n    PUBLIC x: Unknown\n"
	if err := h.TextDocumentDidOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: protocol.DocumentUri(uri), Text: src},
	}); err != nil {
		t.Fatalf("didOpen: %v", err)
	}

	var found *protocol.Diagnostic
	for i, d := range got {
		if d.Code != nil && d.Code.Value == "unknown-type" {
			found = &got[i]
		}
	}
	if found == nil {
		t.Fatalf("expected an unknown-type diagnostic, got %+v", got)
	}
	if found.Severity == nil || *found.Severity != protocol.DiagnosticSeverityWarning {
		t.Fatalf("unknown-type severity = %v, want warning", found.Severity)
	}
}

func TestDidOpenPublishesIntentCountSeverities(t *testing.T) {
	tests := []struct {
		name     string
		count    int
		severity protocol.DiagnosticSeverity
	}{
		{name: "a lot warns", count: 5, severity: protocol.DiagnosticSeverityWarning},
		{name: "too many errors", count: 10, severity: protocol.DiagnosticSeverityError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := NewHandler()
			var got []protocol.Diagnostic
			ctx := capturePublish(&got)
			src := "VERSION 0.4\nFUNCTION work()\n"
			for i := 0; i < tt.count; i++ {
				src += "    > do one step\n"
			}

			if err := h.TextDocumentDidOpen(ctx, &protocol.DidOpenTextDocumentParams{
				TextDocument: protocol.TextDocumentItem{URI: "file:///m.bhaus", Text: src},
			}); err != nil {
				t.Fatalf("didOpen: %v", err)
			}

			for _, d := range got {
				if d.Code != nil && d.Code.Value == "intent-count" {
					if d.Severity == nil || *d.Severity != tt.severity {
						t.Fatalf("intent-count severity = %v, want %v", d.Severity, tt.severity)
					}
					return
				}
			}
			t.Fatalf("expected an intent-count diagnostic, got %+v", got)
		})
	}
}

func TestCleanFileClearsDiagnostics(t *testing.T) {
	h := NewHandler()
	var got []protocol.Diagnostic
	ctx := capturePublish(&got)

	uri := "file:///m.bhaus"
	broken := "VERSION 0.4\nSTRUCT S:\n    PUBLIC x: Missing/Type\n"
	if err := h.TextDocumentDidOpen(ctx, &protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: protocol.DocumentUri(uri), Text: broken},
	}); err != nil {
		t.Fatalf("didOpen: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected diagnostics for the broken file")
	}

	// Fix it. To clear diagnostics, the handler must publish an empty (but non-nil) array.
	clean := "VERSION 0.4\nSTRUCT S:\n    PUBLIC x: Integer\n"
	if err := h.TextDocumentDidChange(ctx, &protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{
			TextDocumentIdentifier: protocol.TextDocumentIdentifier{URI: protocol.DocumentUri(uri)},
		},
		ContentChanges: []any{protocol.TextDocumentContentChangeEventWhole{Text: clean}},
	}); err != nil {
		t.Fatalf("didChange: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected diagnostics cleared, got %+v", got)
	}
}
