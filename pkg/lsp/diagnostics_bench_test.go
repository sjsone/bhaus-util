package lsp

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tliron/glsp"
)

// Keep notification enabled so refresh includes diagnostic analysis and conversion.
func BenchmarkRefreshDiagnostics(b *testing.B) {
	h := NewHandler()
	defer h.Cache.Close()
	for i := 0; i < 20; i++ {
		var source strings.Builder
		fmt.Fprintf(&source, "VERSION 0.4\nSTRUCT Model%d:\n", i)
		for j := 0; j < 30; j++ {
			fmt.Fprintf(&source, "    PUBLIC value%d: Model%d\n", j, (i+1)%20)
		}
		uri := fmt.Sprintf("file:///model%d.bhaus", i)
		if err := h.updateFile(nil, uri, source.String()); err != nil {
			b.Fatal(err)
		}
	}
	ctx := &glsp.Context{Notify: func(string, any) {}}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		h.refreshFiles(ctx)
	}
}
