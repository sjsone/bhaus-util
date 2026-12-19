package mcp

import "github.com/sjsone/bhaus-util/pkg/mcp/tools"

// Tools is the service contract scaffolded from design/pkg/mcp/tools.bhaus. Each method returns its named success type or *tools.Failure.
type Tools interface {
	ListTargets(request tools.ListTargetsRequest) any
	GetIntents(request tools.TargetRequest) any
	PreviewIntentEdit(request tools.IntentEditRequest) any
	EditIntents(request tools.IntentEditRequest) any
	Lint(request tools.DesignRequest) any
}
