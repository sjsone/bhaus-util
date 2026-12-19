package parser

import (
	"testing"

	"github.com/sjsone/bhaus-util/pkg/ast"
)

func TestNamedEnumParsing(t *testing.T) {
	f, err := Parse("enum.bhaus", "VERSION 0.4\nENUM Domain/Status:\n CASE pending\n CASE complete\nSTRUCT Order:\n PUBLIC status: ?Domain/Status\n")
	if err != nil || len(f.Errors) != 0 {
		t.Fatalf("parse: %v, %+v", err, f)
	}
	d, ok := f.Decls[1].(*ast.EnumDecl)
	if !ok || d.Name.String() != "Domain/Status" || len(d.Cases) != 2 || d.Cases[1].Name.Name != "complete" {
		t.Fatalf("bad enum: %+v", f.Decls[1])
	}
	if _, ok := f.Decls[2].(*ast.StructDecl); !ok {
		t.Fatalf("enum swallowed next declaration: %+v", f.Decls)
	}
}

func TestEnumRejectsUnsupportedMembers(t *testing.T) {
	for _, source := range []string{"ENUM Status:", "ENUM Status: CASE accepted(reason: String)", "ENUM Status: CASE accepted = 1", "ENUM Status: PUBLIC accepted", "ENUM Status: CASE accepted\n > do work"} {
		t.Run(source, func(t *testing.T) {
			f, err := Parse("enum.bhaus", source)
			if err != nil {
				t.Fatal(err)
			}
			if len(f.Errors) == 0 {
				t.Fatalf("invalid enum accepted: %s", source)
			}
		})
	}
}
