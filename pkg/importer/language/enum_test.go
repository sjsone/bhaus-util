package language

import (
	"strings"
	"testing"

	"github.com/sjsone/bhaus-util/pkg/importer"
)

func TestPlainEnumImports(t *testing.T) {
	for _, tc := range []struct{ language, path, source string }{
		{"php", "Status.php", "<?php enum Status { case Pending; case Complete; }"},
		{"swift", "Status.swift", "public enum Status { case pending, complete }"},
		{"go", "status.go", "package domain\ntype Status int\nconst (StatusPending Status = iota; StatusComplete)\n"},
	} {
		t.Run(tc.language, func(t *testing.T) {
			imp, err := importer.Get(tc.language)
			if err != nil {
				t.Fatal(err)
			}
			result, err := imp.Import([]importer.SourceFile{{Path: tc.path, Content: tc.source}})
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			for _, f := range result.Files {
				out.WriteString(f.Content)
			}
			for _, want := range []string{"VERSION 0.4", "ENUM ", "CASE pending", "CASE complete"} {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("missing %q:\n%s", want, out.String())
				}
			}
		})
	}
}

func TestEnumsWithAdditionalContractsRemainExternal(t *testing.T) {
	for _, tc := range []struct{ language, path, source string }{
		{"php", "Status.php", "<?php enum Status: string { case Pending = 'waiting'; }"},
		{"swift", "Status.swift", "public enum Status: String { case pending = \"waiting\" }"},
		{"swift", "Status.swift", "public enum Status { case failed(reason: String) }"},
		{"php", "Status.php", "<?php enum Status { case Pending; public function label(): string { return 'waiting'; } }"},
	} {
		t.Run(tc.language+tc.source, func(t *testing.T) {
			imp, err := importer.Get(tc.language)
			if err != nil {
				t.Fatal(err)
			}
			result, err := imp.Import([]importer.SourceFile{{Path: tc.path, Content: tc.source}})
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			for _, f := range result.Files {
				out.WriteString(f.Content)
			}
			if !strings.Contains(out.String(), "EXTERN Status") || strings.Contains(out.String(), "ENUM Status:") {
				t.Fatalf("enum lost its additional contract:\n%s", out.String())
			}
		})
	}
}
