// Package document provides internal parse/edit/save operations for BHaus documents. It has no dependency on CLI, editor or model-provider packages.
package document

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/format"
	"github.com/sjsone/bhaus-util/pkg/parser"
)

// Document owns an editable AST. Source positions refer to the last parse or successful save, not to pending edits. A Document is not safe for concurrent use.
type Document struct {
	file *ast.File
}

// Parse reads one document without resolving INCLUDEs. Syntax errors are fatal; unresolved names and other semantic diagnostics can be handled by the existing fileset linter. Editing a document does not require its dependencies on disk.
func Parse(uri, content string) (*Document, error) {
	file, err := parser.Parse(uri, content)
	if err != nil {
		return nil, err
	}
	if len(file.Errors) > 0 {
		return nil, fmt.Errorf("document: %s: %s", uri, file.Errors[0].Message)
	}
	return &Document{file: file}, nil
}

func Load(path string) (*Document, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return Parse(path, string(content))
}

// File exposes the owned AST for traversal and structural edits. Save refreshes this tree; callers must reacquire node pointers after a successful save.
func (d *Document) File() *ast.File { return d.file }

// IntentTarget resolves a function's qualified name or an owner's qualified name followed by /method. Only declarations in this document are considered. A name must identify exactly one callable; overloads and collisions are rejected.
func (d *Document) IntentTarget(name string) (ast.Node, error) {
	var matches []ast.Node
	method := func(owner *ast.QualifiedName, node ast.Node) {
		if m, ok := node.(*ast.MethodMember); ok && owner.String()+"/"+m.Name.Name == name {
			matches = append(matches, m)
		}
	}
	for _, decl := range d.file.Decls {
		switch n := decl.(type) {
		case *ast.FunctionDecl:
			if n.Name.String() == name {
				matches = append(matches, n)
			}
		case *ast.ClassDecl:
			for _, member := range n.Members {
				method(n.Name, member)
			}
		case *ast.StructDecl:
			for _, member := range n.Members {
				method(n.Name, member)
			}
		case *ast.ProtocolDecl:
			for _, member := range n.Members {
				method(n.Name, member)
			}
		}
	}
	if len(matches) == 0 {
		return nil, fmt.Errorf("document: no method or function matches target %q", name)
	}
	if len(matches) != 1 {
		return nil, fmt.Errorf("document: target %q is ambiguous (%d methods or functions match)", name, len(matches))
	}
	return matches[0], nil
}

func (d *Document) intentSlot(target ast.Node) (*[]*ast.FunctionalIntent, error) {
	var slot *[]*ast.FunctionalIntent
	switch n := target.(type) {
	case *ast.MethodMember:
		if n != nil {
			slot = &n.Intents
		}
	case *ast.FunctionDecl:
		if n != nil {
			slot = &n.Intents
		}
	}
	if slot == nil {
		return nil, fmt.Errorf("document: intent target must be a method or function")
	}
	owned := false
	ast.Inspect(d.file, func(node ast.Node) bool {
		if node == target {
			owned = true
		}
		return !owned
	})
	if !owned {
		return nil, fmt.Errorf("document: intent target does not belong to this document")
	}
	return slot, nil
}

// SetIntents replaces the intents on an exact method or function node belonging to this document. No name-based lookup is needed so overloaded or identically named members cannot be confused. An empty list clears the intents. The whole request is validated before any mutation occurs.
func (d *Document) SetIntents(target ast.Node, texts ...string) error {
	slot, err := d.intentSlot(target)
	if err != nil {
		return err
	}
	intents := make([]*ast.FunctionalIntent, len(texts))
	for i, text := range texts {
		if !utf8.ValidString(text) || strings.ContainsAny(text, "\r\n") || strings.TrimSpace(text) == "" {
			return fmt.Errorf("document: intent %d must be nonempty UTF-8 text on a single line", i+1)
		}
		intent := &ast.FunctionalIntent{Text: strings.TrimSpace(text)}
		if i < len(*slot) && (*slot)[i] != nil {
			// Retain original anchors so nearby comments stay with replacements.
			intent.Base = (*slot)[i].Base
		}
		intents[i] = intent
	}
	*slot = intents
	return nil
}

// AppendIntents adds intents after the existing ones, with the same validation and ownership checks as SetIntents.
func (d *Document) AppendIntents(target ast.Node, texts ...string) error {
	slot, err := d.intentSlot(target)
	if err != nil {
		return err
	}
	existing := *slot
	all := make([]string, 0, len(existing)+len(texts))
	for _, intent := range existing {
		if intent == nil {
			return fmt.Errorf("document: nil existing intent")
		}
		all = append(all, intent.Text)
	}
	all = append(all, texts...)
	return d.SetIntents(target, all...)
}

// ReplaceIntent changes one intent, preserving its source anchor. Index is zero-based, unlike the CLI's user-facing intent numbers.
func (d *Document) ReplaceIntent(target ast.Node, index int, text string) error {
	slot, err := d.intentSlot(target)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(*slot) {
		return fmt.Errorf("document: intent number %d is out of range (target has %d intents)", index+1, len(*slot))
	}
	if !utf8.ValidString(text) || strings.ContainsAny(text, "\r\n") || strings.TrimSpace(text) == "" {
		return fmt.Errorf("document: intent must be nonempty UTF-8 text on a single line")
	}
	old := (*slot)[index]
	if old == nil {
		return fmt.Errorf("document: nil existing intent")
	}
	(*slot)[index] = &ast.FunctionalIntent{Base: old.Base, Text: strings.TrimSpace(text)}
	return nil
}

// RemoveIntent removes one intent without changing the source anchors of the remaining intents. Comments are retained. Index is zero-based.
func (d *Document) RemoveIntent(target ast.Node, index int) error {
	slot, err := d.intentSlot(target)
	if err != nil {
		return err
	}
	if index < 0 || index >= len(*slot) {
		return fmt.Errorf("document: intent number %d is out of range (target has %d intents)", index+1, len(*slot))
	}
	updated := make([]*ast.FunctionalIntent, 0, len(*slot)-1)
	updated = append(updated, (*slot)[:index]...)
	updated = append(updated, (*slot)[index+1:]...)
	*slot = updated
	return nil
}

// Bytes prints the complete current AST. It does not update the tree's source positions or write files.
func (d *Document) Bytes() ([]byte, error) { return format.File(d.file) }

// Save writes the complete formatted document using a temporary file in the destination directory and an atomic rename. Validation and writing finish before the destination is replaced. Existing regular-file permissions are retained. Symlinks and other nonregular destinations are rejected. Only this document is saved; INCLUDE targets are never rewritten.
func (d *Document) Save(path string) error {
	content, err := d.Bytes()
	if err != nil {
		return err
	}
	updated, err := Parse(path, string(content))
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("document: destination is not a regular file: %s", path)
		}
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".bhaus-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	d.file = updated.file
	return nil
}
