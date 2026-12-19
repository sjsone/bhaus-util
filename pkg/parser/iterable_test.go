package parser

import (
	"github.com/sjsone/bhaus-util/pkg/ast"
	"testing"
)

func TestIterableTypeNesting(t *testing.T) {
	f, err := Parse("iterable.bhaus", "VERSION 0.4\nEXTERN User\nFUNCTION consume(values: ?Iterable[Array[User]]): Iterable[String] | Integer\n")
	if err != nil || len(f.Errors) != 0 {
		t.Fatalf("parse: %v, %+v", err, f)
	}
	fn := f.Decls[2].(*ast.FunctionDecl)
	var iterables int
	var named bool
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.IterableType:
			iterables++
		case *ast.NamedType:
			named = n.Name.String() == "User"
		}
		return true
	})
	if iterables != 2 || !named {
		t.Fatalf("iterables=%d, named user=%v", iterables, named)
	}
}

func TestRemovedAliasesAreNotBuiltInTypes(t *testing.T) {
	for _, name := range []string{"Char", "Int", "UInt", "UFloat", "Bool"} {
		f, err := Parse("alias.bhaus", "FUNCTION consume("+name+")\n")
		if err != nil || len(f.Errors) != 0 {
			t.Fatalf("parse %s: %v", name, err)
		}
		fn := f.Decls[0].(*ast.FunctionDecl)
		if _, ok := fn.Params[0].Type.(*ast.NamedType); !ok {
			t.Errorf("%s is still a built-in type: %T", name, fn.Params[0].Type)
		}
	}
	f, err := Parse("alias.bhaus", "FUNC consume()\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Errors) == 0 {
		t.Fatal("FUNC is still accepted")
	}
}
