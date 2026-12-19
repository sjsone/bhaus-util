package lsp

import (
	"sort"

	"github.com/sjsone/bhaus-util/pkg/lint"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// publishDiagnostics shares one lint analysis across all open buffers, publishing an empty array for clean documents so clients clear stale diagnostics.
func (h *Handler) publishDiagnostics(context *glsp.Context) {
	if context == nil {
		return // no client to notify (e.g. in tests)
	}

	targets := make([]string, 0, len(h.openDocuments))
	for uri := range h.openDocuments {
		targets = append(targets, uri)
	}
	if len(targets) == 0 {
		return
	}
	sort.Strings(targets)
	grouped := make(map[string][]lint.Diagnostic, len(targets))
	for _, d := range lint.CheckFiles(h.Files, targets) {
		grouped[d.URI] = append(grouped[d.URI], d)
	}
	for _, uri := range targets {
		context.Notify(protocol.ServerTextDocumentPublishDiagnostics, protocol.PublishDiagnosticsParams{
			URI: h.clientURI(uri), Diagnostics: protocolDiagnostics(grouped[uri]),
		})
	}
}

func (h *Handler) clientURI(uri string) string {
	if original, ok := h.clientURIs[uri]; ok {
		return original
	}
	return uri
}

func protocolDiagnostics(diags []lint.Diagnostic) []protocol.Diagnostic {
	out := make([]protocol.Diagnostic, 0, len(diags))
	source := "bhaus"
	for _, d := range diags {
		severity := protocol.DiagnosticSeverityError
		if d.Severity == lint.Warning {
			severity = protocol.DiagnosticSeverityWarning
		}

		// Ensure a visible, non-empty range even for zero-width spans (e.g. a "missing VERSION" diagnostic anchored at the start of the document).
		start := protocol.Position{Line: d.Span.Start.Line, Character: d.Span.Start.Column}
		end := protocol.Position{Line: d.Span.End.Line, Character: d.Span.End.Column}
		if end.Line < start.Line || (end.Line == start.Line && end.Character <= start.Character) {
			end = protocol.Position{Line: start.Line, Character: start.Character + 1}
		}

		rule := d.Rule
		out = append(out, protocol.Diagnostic{
			Range:    protocol.Range{Start: start, End: end},
			Severity: &severity,
			Source:   &source,
			Code:     &protocol.IntegerOrString{Value: rule},
			Message:  d.Message,
		})
	}

	return out
}
