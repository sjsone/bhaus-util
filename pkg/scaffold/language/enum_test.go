package language

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

func TestNamedEnumScaffolding(t *testing.T) {
	d := &ast.EnumDecl{Name: qname("Domain", "Status"), Cases: []*ast.EnumCase{{Name: &ast.Ident{Name: "pending"}}, {Name: &ast.Ident{Name: "complete"}}}}
	for _, tc := range []struct{ lang, definition, first, last string }{
		{"php", "enum Status", "case pending;", "case complete;"},
		{"swift", "public enum Status", "case pending", "case complete"},
		{"typescript", "export type Status", "\"pending\"", "\"complete\""},
		{"go", "type Status string", "StatusPending Status = \"pending\"", "StatusComplete Status = \"complete\""},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			out := render(t, mustGet(t, tc.lang), d)
			for _, want := range []string{tc.definition, tc.first, tc.last} {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q:\n%s", want, out)
				}
			}
		})
	}
}
