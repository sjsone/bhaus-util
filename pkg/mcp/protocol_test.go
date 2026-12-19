package mcp

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"
	"time"

	protocol "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sjsone/bhaus-util/pkg/mcp/tools"
	"github.com/sjsone/bhaus-util/pkg/version"
)

func TestMCPDiscoveryAndToolCalls(t *testing.T) {
	server, _ := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, ct := protocol.NewInMemoryTransports()
	session, err := server.protocol.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client := protocol.NewClient(&protocol.Implementation{Name: "bhaus-test"}, nil)
	connection, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if got := connection.InitializeResult().ServerInfo; got.Name != "bhaus-util" || got.Version != version.Version {
		t.Fatalf("incorrect server identity: %+v", got)
	}
	listed, err := connection.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
		if tool.InputSchema == nil || tool.OutputSchema == nil || tool.Annotations == nil {
			t.Fatalf("incomplete tool metadata: %+v", tool)
		}
		if tool.Annotations.ReadOnlyHint != (tool.Name != "edit_intents") {
			t.Fatalf("incorrect read-only hint: %+v", tool)
		}
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"edit_intents", "get_intents", "lint", "list_targets", "preview_intent_edit"}) {
		t.Fatalf("unexpected toolset: %v", names)
	}
	call := func(name string, args any) *protocol.CallToolResult {
		t.Helper()
		value, err := connection.CallTool(ctx, &protocol.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	page := call("list_targets", map[string]any{"path": "model.bhaus", "limit": nil})
	if page.IsError {
		t.Fatalf("nullable default limit failed: %+v", page)
	}
	read := call("get_intents", map[string]any{"path": "model.bhaus", "target": "Domain/lookup"})
	if read.IsError {
		t.Fatalf("read failed: %+v", read)
	}
	data, _ := json.Marshal(read.StructuredContent)
	var intents tools.IntentList
	if err := json.Unmarshal(data, &intents); err != nil {
		t.Fatal(err)
	}
	if len(intents.Intents) != 1 || intents.Revision != revision([]byte(testDesign)) {
		t.Fatalf("invalid structured result: %s", data)
	}
	edit := map[string]any{"path": "model.bhaus", "target": "Domain/lookup", "expectedRevision": intents.Revision, "operation": map[string]any{"append": []string{"record access"}}}
	preview := call("preview_intent_edit", edit)
	if preview.IsError {
		t.Fatalf("preview failed: %+v", preview)
	}
	applied := call("edit_intents", edit)
	if applied.IsError {
		t.Fatalf("edit failed: %+v", applied)
	}
	stale := call("edit_intents", edit)
	data, _ = json.Marshal(stale.StructuredContent)
	var problem tools.Failure
	json.Unmarshal(data, &problem)
	if !stale.IsError || problem.Code != "revision_conflict" || problem.CurrentRevision == nil {
		t.Fatalf("unstructured revision error: %s", data)
	}
	for _, args := range []any{
		map[string]any{},
		map[string]any{"path": "model.bhaus", "target": "Domain/lookup", "unexpected": true},
		map[string]any{"path": "model.bhaus", "target": "Domain/lookup", "expectedRevision": intents.Revision, "operation": map[string]any{"clear": false}},
		map[string]any{"path": "model.bhaus", "target": "Domain/lookup", "expectedRevision": intents.Revision, "operation": map[string]any{"remove": 1, "clear": true}},
	} {
		failed := call("edit_intents", args)
		data, _ := json.Marshal(failed.StructuredContent)
		var problem tools.Failure
		json.Unmarshal(data, &problem)
		if !failed.IsError || problem.Code != "invalid_request" {
			t.Fatalf("schema error not returned as structured failure: %s", data)
		}
	}
	linted := call("lint", map[string]any{"path": "model.bhaus"})
	if linted.IsError {
		t.Fatalf("lint failed: %+v", linted)
	}
}
