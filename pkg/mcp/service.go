package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/pmezard/go-difflib/difflib"
	"github.com/sjsone/bhaus-util/internal/document"
	"github.com/sjsone/bhaus-util/pkg/ast"
	"github.com/sjsone/bhaus-util/pkg/format"
	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
)

type toolService struct {
	fs     *workspaceFS
	editMu *sync.Mutex
	ctx    context.Context
}

var _ Tools = (*toolService)(nil)

func (s *toolService) withContext(ctx context.Context) *toolService {
	return &toolService{fs: s.fs, editMu: s.editMu, ctx: ctx}
}

type callable struct {
	target tools.Target
	node   ast.Node
}

func targets(file *ast.File, path string) ([]callable, *tools.Failure) {
	entries := make([]callable, 0)
	add := func(name, kind string, node ast.Node) *tools.Failure {
		// Reuse the canonical AST printer for signatures, without printing bodies.
		var decl ast.Decl
		switch n := node.(type) {
		case *ast.FunctionDecl:
			copy := *n
			copy.Intents = nil
			decl = &copy
		case *ast.MethodMember:
			copy := *n
			copy.Intents = nil
			decl = &ast.ClassDecl{Name: &ast.QualifiedName{Segments: []*ast.Ident{{Name: "Signature"}}}, Members: []ast.ClassMember{&copy}}
		}
		content, err := format.File(&ast.File{Decls: []ast.Decl{decl}})
		if err != nil {
			return failure("syntax_error", "%v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(content)), "\n")
		signature := lines[len(lines)-1]
		entries = append(entries, callable{node: node, target: tools.Target{
			Name: name, Kind: kind, Signature: strings.TrimSpace(signature),
			Location: location(path, node.Pos()), IntentCount: len(intents(node)),
		}})
		return nil
	}
	for _, decl := range file.Decls {
		var owner string
		var members []ast.Node
		switch n := decl.(type) {
		case *ast.FunctionDecl:
			if problem := add(n.Name.String(), "function", n); problem != nil {
				return nil, problem
			}
		case *ast.ClassDecl:
			owner = n.Name.String()
			for _, member := range n.Members {
				members = append(members, member)
			}
		case *ast.StructDecl:
			owner = n.Name.String()
			for _, member := range n.Members {
				members = append(members, member)
			}
		case *ast.ProtocolDecl:
			owner = n.Name.String()
			for _, member := range n.Members {
				members = append(members, member)
			}
		}
		for _, member := range members {
			if method, ok := member.(*ast.MethodMember); ok {
				if problem := add(owner+"/"+method.Name.Name, "method", method); problem != nil {
					return nil, problem
				}
			}
		}
	}
	counts := make(map[string]int)
	for _, entry := range entries {
		counts[entry.target.Name]++
	}
	for i := range entries {
		entries[i].target.Ambiguous = counts[entries[i].target.Name] > 1
	}
	return entries, nil
}

func location(path string, pos ast.Pos) tools.SourceLocation {
	return tools.SourceLocation{Path: path, Line: int(pos.Line) + 1, Column: int(pos.Column) + 1}
}

func intents(node ast.Node) []tools.Intent {
	var values []*ast.FunctionalIntent
	switch n := node.(type) {
	case *ast.MethodMember:
		values = n.Intents
	case *ast.FunctionDecl:
		values = n.Intents
	}
	result := make([]tools.Intent, len(values))
	for i, intent := range values {
		result[i] = tools.Intent{Number: i + 1, Text: intent.Text}
	}
	return result
}

func findTarget(doc *document.Document, path, name string) (callable, *tools.Failure) {
	all, problem := targets(doc.File(), path)
	if problem != nil {
		return callable{}, problem
	}
	for _, entry := range all {
		if entry.target.Name == name {
			if entry.target.Ambiguous {
				return callable{}, failure("ambiguous_target", "target %q matches multiple callables", name)
			}
			return entry, nil
		}
	}
	return callable{}, failure("target_not_found", "no method or function matches %q in the named document", name)
}

func parseDocument(path string, content []byte) (*document.Document, *tools.Failure) {
	if !utf8.Valid(content) {
		return nil, failure("syntax_error", "document is not valid UTF-8")
	}
	doc, err := document.Parse(path, string(content))
	if err != nil {
		return nil, failure("syntax_error", "%v", err)
	}
	return doc, nil
}

type targetCursor struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
	Offset   int    `json:"offset"`
}

func (s *toolService) ListTargets(request tools.ListTargetsRequest) any {
	limit := 100
	if request.Limit != nil {
		limit = *request.Limit
	}
	if limit < 1 || limit > 1000 {
		return failure("invalid_request", "limit must be between 1 and 1000")
	}
	path, content, problem := s.fs.read(request.Path)
	if problem != nil {
		return problem
	}
	doc, problem := parseDocument(path, content)
	if problem != nil {
		return problem
	}
	all, problem := targets(doc.File(), path)
	if problem != nil {
		return problem
	}
	hash := revision(content)
	offset := 0
	if request.Cursor != nil {
		var cursor targetCursor
		data, err := base64.RawURLEncoding.DecodeString(*request.Cursor)
		if err != nil || json.Unmarshal(data, &cursor) != nil || cursor.Path != path || cursor.Revision != hash || cursor.Offset < 1 || cursor.Offset >= len(all) {
			return failure("invalid_cursor", "cursor is invalid or its document revision has changed")
		}
		offset = cursor.Offset
	}
	end := min(offset+limit, len(all))
	result := tools.TargetList{Path: path, Revision: hash, Targets: make([]tools.Target, 0, end-offset)}
	for _, entry := range all[offset:end] {
		result.Targets = append(result.Targets, entry.target)
	}
	if end < len(all) {
		data, _ := json.Marshal(targetCursor{Path: path, Revision: hash, Offset: end})
		cursor := base64.RawURLEncoding.EncodeToString(data)
		result.NextCursor = &cursor
	}
	return result
}

func (s *toolService) GetIntents(request tools.TargetRequest) any {
	path, content, problem := s.fs.read(request.Path)
	if problem != nil {
		return problem
	}
	doc, problem := parseDocument(path, content)
	if problem != nil {
		return problem
	}
	entry, problem := findTarget(doc, path, request.Target)
	if problem != nil {
		return problem
	}
	return tools.IntentList{Path: path, Revision: revision(content), Target: entry.target, Intents: intents(entry.node)}
}

func applyOperation(doc *document.Document, node ast.Node, op tools.IntentEdit) *tools.Failure {
	count := 0
	for _, present := range []bool{op.Set != nil, op.Append != nil, op.Replace != nil, op.Remove != nil, op.Clear != nil} {
		if present {
			count++
		}
	}
	if count != 1 {
		return failure("invalid_request", "choose exactly one intent operation")
	}
	var texts []string
	if op.Set != nil {
		texts = *op.Set
	} else if op.Append != nil {
		texts = *op.Append
	} else if op.Replace != nil {
		texts = []string{op.Replace.Text}
	}
	if (op.Set != nil || op.Append != nil) && len(texts) == 0 {
		return failure("invalid_request", "set and append require at least one intent; use clear to remove all")
	}
	for _, text := range texts {
		if !utf8.ValidString(text) || strings.ContainsAny(text, "\r\n") || strings.TrimSpace(text) == "" || strings.HasPrefix(strings.TrimSpace(text), ">") {
			return failure("invalid_intent", "intent text must be nonempty UTF-8 on one line, without the leading >")
		}
	}
	var err error
	switch {
	case op.Set != nil:
		err = doc.SetIntents(node, texts...)
	case op.Append != nil:
		err = doc.AppendIntents(node, texts...)
	case op.Replace != nil:
		if op.Replace.Number < 1 || op.Replace.Number > len(intents(node)) {
			return failure("invalid_intent_number", "intent number is outside this target's 1-based intent list")
		}
		err = doc.ReplaceIntent(node, op.Replace.Number-1, op.Replace.Text)
	case op.Remove != nil:
		if *op.Remove < 1 || *op.Remove > len(intents(node)) {
			return failure("invalid_intent_number", "intent number is outside this target's 1-based intent list")
		}
		err = doc.RemoveIntent(node, *op.Remove-1)
	case op.Clear != nil:
		if !*op.Clear {
			return failure("invalid_request", "clear must be true when supplied")
		}
		err = doc.SetIntents(node)
	}
	if err != nil {
		return failure("invalid_intent", "%v", err)
	}
	return nil
}

type proposedEdit struct {
	path    string
	before  []byte
	after   []byte
	intents []tools.Intent
	old     []tools.Intent
}

func (s *toolService) prepare(request tools.IntentEditRequest) (*proposedEdit, *tools.Failure) {
	if request.ExpectedRevision == "" {
		return nil, failure("invalid_request", "expectedRevision is required; read the document first")
	}
	path, content, problem := s.fs.read(request.Path)
	if problem != nil {
		return nil, problem
	}
	if current := revision(content); current != request.ExpectedRevision {
		return nil, conflict(current)
	}
	doc, problem := parseDocument(path, content)
	if problem != nil {
		return nil, problem
	}
	entry, problem := findTarget(doc, path, request.Target)
	if problem != nil {
		return nil, problem
	}
	before := intents(entry.node)
	if problem = applyOperation(doc, entry.node, request.Operation); problem != nil {
		return nil, problem
	}
	after, err := doc.Bytes()
	if err != nil {
		return nil, failure("syntax_error", "%v", err)
	}
	return &proposedEdit{path: path, before: content, after: after, old: before, intents: intents(entry.node)}, nil
}

func (s *toolService) PreviewIntentEdit(request tools.IntentEditRequest) any {
	edit, problem := s.prepare(request)
	if problem != nil {
		return problem
	}
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: difflib.SplitLines(string(edit.before)), B: difflib.SplitLines(string(edit.after)),
		FromFile: edit.path, ToFile: edit.path, Context: 3,
	})
	if err != nil {
		return failure("invalid_request", "%v", err)
	}
	return tools.IntentEditPreview{Path: edit.path, Target: request.Target, BaseRevision: revision(edit.before),
		ProposedRevision: revision(edit.after), Before: edit.old, After: edit.intents, Diff: diff}
}

func (s *toolService) EditIntents(request tools.IntentEditRequest) any {
	s.editMu.Lock()
	defer s.editMu.Unlock()
	edit, problem := s.prepare(request)
	if problem != nil {
		return problem
	}
	if err := s.ctx.Err(); err != nil {
		return failure("write_failed", "edit cancelled before saving: %v", err)
	}
	changed := string(edit.before) != string(edit.after)
	if changed {
		if problem := s.fs.atomicReplace(s.ctx, edit.path, request.ExpectedRevision, edit.after); problem != nil {
			return problem
		}
	} else {
		_, current, problem := s.fs.read(edit.path)
		if problem != nil {
			return problem
		}
		if hash := revision(current); hash != request.ExpectedRevision {
			return conflict(hash)
		}
	}
	return tools.IntentEditResult{Path: edit.path, Target: request.Target, PreviousRevision: revision(edit.before),
		Revision: revision(edit.after), Changed: changed, Intents: edit.intents}
}
