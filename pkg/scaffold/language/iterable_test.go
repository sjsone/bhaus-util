package language

import (
	"github.com/sjsone/bhaus-util/pkg/ast"
	"strings"
	"testing"
)

func TestIterableScaffolding(t *testing.T) {
	typ := &ast.IterableType{Elem: &ast.SimpleType{Name: "String"}}
	for _, tc := range []struct{ lang, want string }{{"go", "func(func(string) bool)"}, {"php", "iterable"}, {"swift", "any Sequence<String>"}, {"typescript", "Iterable<string>"}} {
		t.Run(tc.lang, func(t *testing.T) {
			out := render(t, mustGet(t, tc.lang), &ast.FunctionDecl{Name: qname("consume"), Params: []*ast.Parameter{{Name: &ast.Ident{Name: "values"}, Type: typ}}})
			if !strings.Contains(out, tc.want) {
				t.Fatalf("expected %q in:\n%s", tc.want, out)
			}
		})
	}
}
