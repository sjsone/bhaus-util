package lsp

import (
	"os"

	"github.com/sjsone/bhaus-util/pkg/analysis"
	"github.com/sjsone/bhaus-util/pkg/include"
	"github.com/sjsone/bhaus-util/pkg/util"
	"github.com/tliron/glsp"
	protocol "github.com/tliron/glsp/protocol_3_16"
)

// TextDocumentDidOpen handles the textDocument/didOpen notification
func (h *Handler) TextDocumentDidOpen(context *glsp.Context, params *protocol.DidOpenTextDocumentParams) error {
	uri := util.CanonicalURI(string(params.TextDocument.URI))
	content := params.TextDocument.Text
	logger.Infof("didOpen: %s (%d bytes)", uri, len(content))
	h.clientURIs[uri] = string(params.TextDocument.URI)
	return h.updateFile(context, uri, content)
}

// TextDocumentDidChange handles the textDocument/didChange notification
func (h *Handler) TextDocumentDidChange(context *glsp.Context, params *protocol.DidChangeTextDocumentParams) error {
	uri := util.CanonicalURI(string(params.TextDocument.URI))

	// glsp decodes changes into TextDocumentContentChangeEventWhole or TextDocumentContentChangeEvent structs; asserting map[string]any would silently discard edits.
	var content string
	var found bool
	for _, change := range params.ContentChanges {
		switch c := change.(type) {
		case protocol.TextDocumentContentChangeEventWhole:
			content, found = c.Text, true
		case protocol.TextDocumentContentChangeEvent:
			content, found = c.Text, true
		}
	}
	if !found {
		// Ignore missing change payloads. An intentional empty document still sets found through a Whole change.
		logger.Debugf("didChange: %s had no usable content change; ignoring", uri)
		return nil
	}
	logger.Infof("didChange: %s (%d bytes)", uri, len(content))
	return h.updateFile(context, uri, content)
}

// updateFile parses the given content. It caches the resulting AST. It rebuilds the symbol table and republishes diagnostics for open buffers.
func (h *Handler) updateFile(context *glsp.Context, uri, content string) error {
	uri = util.CanonicalURI(uri)
	file, err := h.Cache.Parse(uri, content)
	if err != nil {
		return err
	}

	h.Documents[uri] = content
	h.Files[uri] = file
	h.openDocuments[uri] = true

	h.refreshFiles(context)

	logger.Infof("parsed %s: %d decls, %d comments, %d error(s)",
		uri, len(file.Decls), len(file.Comments), len(file.Errors))

	return nil
}

// TextDocumentDidClose releases the editor buffer. If another open document includes this file, refreshFiles reloads its saved contents from disk.
func (h *Handler) TextDocumentDidClose(context *glsp.Context, params *protocol.DidCloseTextDocumentParams) error {
	uri := util.CanonicalURI(string(params.TextDocument.URI))

	if !h.openDocuments[uri] {
		logger.Debugf("didClose: %s was not open, nothing to release", uri)
		return nil
	}

	logger.Infof("didClose: releasing %s", uri)
	closedURI := h.clientURI(uri)
	delete(h.openDocuments, uri)
	delete(h.clientURIs, uri)
	h.removeFile(uri)
	h.refreshFiles(context)
	// Clear the closed buffer's diagnostics even when it remains an INCLUDE.
	if context != nil {
		context.Notify(protocol.ServerTextDocumentPublishDiagnostics, protocol.PublishDiagnosticsParams{
			URI: closedURI, Diagnostics: []protocol.Diagnostic{},
		})
	}

	return nil
}

// TextDocumentDidSave handles the textDocument/didSave notification
func (h *Handler) TextDocumentDidSave(context *glsp.Context, params *protocol.DidSaveTextDocumentParams) error {
	// The document is already up to date from didChange. There is nothing to do.
	return nil
}

// WorkspaceDidChangeWatchedFiles handles the workspace/didChangeWatchedFiles notification
func (h *Handler) WorkspaceDidChangeWatchedFiles(context *glsp.Context, params *protocol.DidChangeWatchedFilesParams) error {
	for _, change := range params.Changes {
		uri := util.CanonicalURI(string(change.URI))
		// The client owns open buffers, including unsaved edits and files deleted on disk. Only invalidate disk-backed dependencies.
		if !h.openDocuments[uri] {
			h.removeFile(uri)
		}
	}
	// Re-expand patterns for creates as well as changes and deletions.
	h.refreshFiles(context)
	return nil
}

func (h *Handler) removeFile(uri string) {
	delete(h.Documents, uri)
	delete(h.Files, uri)
	h.Cache.Remove(uri)
}

// refreshFiles traces INCLUDEs from open buffers, reusing cached parses until invalidated by a file event. A fresh traversal handles changed patterns, shared dependencies and cycles without retaining unreachable trees.
func (h *Handler) refreshFiles(context *glsp.Context) {
	reachable := make(map[string]bool)
	var visit func(string)
	visit = func(uri string) {
		if reachable[uri] {
			return
		}
		reachable[uri] = true
		for _, match := range include.Match(uri, h.Documents[uri]) {
			matchURI := util.PathToURI(match)
			if reachable[matchURI] {
				continue
			}
			if _, exists := h.Files[matchURI]; !exists {
				content, err := loadFileContent(match)
				if err != nil {
					logger.Errorf("includes: cannot read %s: %v", match, err)
					continue
				}
				file, err := h.Cache.Parse(matchURI, content)
				if err != nil {
					logger.Errorf("includes: cannot parse %s: %v", match, err)
					continue
				}
				h.Documents[matchURI] = content
				h.Files[matchURI] = file
			}
			visit(matchURI)
		}
	}
	for uri := range h.openDocuments {
		visit(uri)
	}
	for uri := range h.Files {
		if !reachable[uri] {
			h.removeFile(uri)
		}
	}
	h.Table = analysis.BuildSymbolTable(h.Files)
	// Resolution uses the shared fileset so even another open document's diagnostics can change when declarations are added or removed.
	h.publishDiagnostics(context)
}

func loadFileContent(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(content), nil
}
