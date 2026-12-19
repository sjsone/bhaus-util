package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"

	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
	"github.com/sjsone/bhaus-util/pkg/version"
)

type Server struct {
	workspace string
	tools     Tools
	fs        *workspaceFS
	protocol  *protocol.Server
}

func (r *Server) RunStdio() bool {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := r.protocol.Run(ctx, &protocol.StdioTransport{})
	if err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintf(os.Stderr, "bhaus-util mcp: %v\n", err)
		return false
	}
	return true
}

// NewServer creates a server bound to the workspace. Call Close after the transport stops to release the workspace handle.
func NewServer(workspace string) (*Server, error) {
	fs, err := openWorkspace(workspace)
	if err != nil {
		return nil, err
	}
	service := &toolService{fs: fs, editMu: new(sync.Mutex), ctx: context.Background()}
	sdk := protocol.NewServer(&protocol.Implementation{Name: "bhaus-util", Version: version.Version}, nil)
	registrations := []error{
		register[tools.ListTargetsRequest, tools.TargetList](sdk, service, "list_targets", "List functions and methods in one workspace-relative .bhaus file. Returns signatures, ambiguity flags, intent counts, revision and bounded pagination.", true, (*toolService).ListTargets),
		register[tools.TargetRequest, tools.IntentList](sdk, service, "get_intents", "Read one exact function or Owner/method target in a workspace-relative design file. Returns 1-based intent numbers and the document revision required for editing.", true, (*toolService).GetIntents),
		register[tools.IntentEditRequest, tools.IntentEditPreview](sdk, service, "preview_intent_edit", "Preview exactly one set, append, replace, remove or clear operation. Requires the current revision; returns before/after intents and a whole-document diff without writing.", true, (*toolService).PreviewIntentEdit),
		register[tools.IntentEditRequest, tools.IntentEditResult](sdk, service, "edit_intents", "Apply one intent operation using the expected document revision and 1-based intent numbers. Atomically saves the complete formatted design, preserving comments and signatures. Never edits INCLUDE targets.", false, (*toolService).EditIntents),
		register[tools.DesignRequest, tools.LintResult](sdk, service, "lint", "Lint one workspace-relative design using its confined INCLUDE context. Design errors are normal diagnostics; incomplete context is reported explicitly. Does not write files.", true, (*toolService).Lint),
	}
	for _, err := range registrations {
		if err != nil {
			fs.root.Close()
			return nil, err
		}
	}
	return &Server{workspace: fs.path, tools: service, fs: fs, protocol: sdk}, nil
}

func (r *Server) Close() error { return r.fs.root.Close() }
