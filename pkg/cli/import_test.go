package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHandleImportWritesGoDesign(t *testing.T) {
	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "user.go")
	if err := os.WriteFile(sourcePath, []byte("package model\n\ntype User struct { ID int64 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "design")
	code := -1
	captureStderr(t, func() {
		code = handleImport([]string{"go", "--out-dir", outDir, sourceDir})
	})
	if code != 0 {
		t.Fatalf("handleImport returned %d", code)
	}
	content, err := os.ReadFile(filepath.Join(outDir, "model.bhaus"))
	if err != nil {
		t.Fatalf("reading generated design: %v", err)
	}
	if !strings.Contains(string(content), "STRUCT Model/User:") {
		t.Fatalf("unexpected generated design:\n%s", content)
	}
}

func TestHandleImportWritesSwiftDesign(t *testing.T) {
	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "ContentView.swift")
	source := "import SwiftUI\nstruct ContentView: View { @State private var count = 0; var body: some View { Text(\"Count\") } }\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "design")
	code := -1
	captureStderr(t, func() {
		code = handleImport([]string{"swift", "--out-dir", outDir, sourceDir})
	})
	if code != 0 {
		t.Fatalf("handleImport returned %d", code)
	}
	content, err := os.ReadFile(filepath.Join(outDir, "contentView.bhaus"))
	if err != nil {
		t.Fatalf("reading generated design: %v", err)
	}
	for _, want := range []string{"STRUCT ContentView:", "PRIVATE count: Integer", "PUBLIC body: View"} {
		if !strings.Contains(string(content), want) {
			t.Fatalf("generated design does not contain %q:\n%s", want, content)
		}
	}
}

func TestHandleImportWritesPHPDesign(t *testing.T) {
	sourceDir := t.TempDir()
	sourcePath := filepath.Join(sourceDir, "User.php")
	source := "<?php\nnamespace App\\Domain;\nfinal class User { public int $id; }\n"
	if err := os.WriteFile(sourcePath, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "design")
	code := -1
	captureStderr(t, func() {
		code = handleImport([]string{"php", "--out-dir", outDir, sourceDir})
	})
	if code != 0 {
		t.Fatalf("handleImport returned %d", code)
	}
	content, err := os.ReadFile(filepath.Join(outDir, "user.bhaus"))
	if err != nil {
		t.Fatalf("reading generated design: %v", err)
	}
	for _, want := range []string{"CLASS Domain/User:", "PUBLIC id: Integer"} {
		if !strings.Contains(string(content), want) {
			t.Fatalf("generated design does not contain %q:\n%s", want, content)
		}
	}
}

func TestCollectImportSourcesSkipsIgnoredDirectories(t *testing.T) {
	root := t.TempDir()
	for _, relative := range []string{"main.go", "vendor/dependency.go", ".hidden/secret.go", "testdata/fixture.go"} {
		path := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("package sample\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := collectImportSources([]string{root}, []string{".go"})
	if err != nil {
		t.Fatalf("collectImportSources: %v", err)
	}
	if len(sources) != 1 || sources[0].Path != "main.go" {
		t.Fatalf("got %#v, want only main.go", sources)
	}
}

func TestHandleImportReportsAndDoesNotWriteEmptyPackage(t *testing.T) {
	sourceDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceDir, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "design")
	code := -1
	stderr := captureStderr(t, func() {
		code = handleImport([]string{"go", "--out-dir", outDir, sourceDir})
	})
	if code != 0 {
		t.Fatalf("handleImport returned %d; stderr:\n%s", code, stderr)
	}
	want := "skipped main.bhaus: package main has no importable declarations"
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr does not contain %q:\n%s", want, stderr)
	}
	if _, err := os.Stat(filepath.Join(outDir, "main.bhaus")); !os.IsNotExist(err) {
		t.Fatalf("main.bhaus should not exist; stat error: %v", err)
	}
}
