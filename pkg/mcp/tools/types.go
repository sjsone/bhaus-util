// Package tools defines the request and result types scaffolded from the MCP designs.
package tools

type DesignRequest struct {
	Path string `json:"path"`
}

type Diagnostic struct {
	Location SourceLocation `json:"location"`
	Severity string         `json:"severity"`
	Rule     string         `json:"rule"`
	Message  string         `json:"message"`
}

type Failure struct {
	Code            string  `json:"code"`
	Message         string  `json:"message"`
	CurrentRevision *string `json:"currentRevision,omitempty"`
}

type IncludeIssue struct {
	Location SourceLocation `json:"location"`
	Pattern  string         `json:"pattern"`
	Reason   string         `json:"reason"`
	Message  string         `json:"message"`
}

type Intent struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

type IntentEdit struct {
	Set     *[]string          `json:"set,omitempty"`
	Append  *[]string          `json:"append,omitempty"`
	Replace *IntentReplacement `json:"replace,omitempty"`
	Remove  *int               `json:"remove,omitempty"`
	Clear   *bool              `json:"clear,omitempty"`
}

type IntentEditPreview struct {
	Path             string   `json:"path"`
	Target           string   `json:"target"`
	BaseRevision     string   `json:"baseRevision"`
	ProposedRevision string   `json:"proposedRevision"`
	Before           []Intent `json:"before"`
	After            []Intent `json:"after"`
	Diff             string   `json:"diff"`
}

type IntentEditRequest struct {
	Path             string     `json:"path"`
	Target           string     `json:"target"`
	ExpectedRevision string     `json:"expectedRevision"`
	Operation        IntentEdit `json:"operation"`
}

type IntentEditResult struct {
	Path             string   `json:"path"`
	Target           string   `json:"target"`
	PreviousRevision string   `json:"previousRevision"`
	Revision         string   `json:"revision"`
	Changed          bool     `json:"changed"`
	Intents          []Intent `json:"intents"`
}

type IntentList struct {
	Path     string   `json:"path"`
	Revision string   `json:"revision"`
	Target   Target   `json:"target"`
	Intents  []Intent `json:"intents"`
}

type IntentReplacement struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

type LintResult struct {
	Path            string         `json:"path"`
	Revision        string         `json:"revision"`
	Diagnostics     []Diagnostic   `json:"diagnostics"`
	LoadedFiles     []string       `json:"loadedFiles"`
	IncludeIssues   []IncludeIssue `json:"includeIssues"`
	ContextComplete bool           `json:"contextComplete"`
}

type ListTargetsRequest struct {
	Path   string  `json:"path"`
	Limit  *int    `json:"limit,omitempty"`
	Cursor *string `json:"cursor,omitempty"`
}

type SourceLocation struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
}

type Target struct {
	Name        string         `json:"name"`
	Kind        string         `json:"kind"`
	Signature   string         `json:"signature"`
	Location    SourceLocation `json:"location"`
	IntentCount int            `json:"intentCount"`
	Ambiguous   bool           `json:"ambiguous"`
}

type TargetList struct {
	Path       string   `json:"path"`
	Revision   string   `json:"revision"`
	Targets    []Target `json:"targets"`
	NextCursor *string  `json:"nextCursor"`
}

type TargetRequest struct {
	Path   string `json:"path"`
	Target string `json:"target"`
}
