package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestNotification_ToolResultPreservesNameAcrossPartialUpdates(t *testing.T) {
	s := &acpSession{ctx: context.Background(), events: make(chan core.Event, 16)}
	notify := func(update string) {
		t.Helper()
		s.onNotification("session/update", json.RawMessage(`{"sessionId":"s1","update":`+update+`}`))
	}
	check := func(eventType core.EventType, wantName string) {
		t.Helper()
		select {
		case ev := <-s.events:
			if ev.Type != eventType || ev.ToolName != wantName {
				t.Fatalf("event = %+v, want type %v and tool name %q", ev, eventType, wantName)
			}
		default:
			t.Fatal("missing tool event")
		}
	}

	notify(`{"sessionUpdate":"tool_call","toolCallId":"opaque-read","title":"read","kind":"read"}`)
	check(core.EventToolUse, "read")
	notify(`{"sessionUpdate":"tool_call","toolCallId":"opaque-shell","title":"shell","kind":"execute"}`)
	check(core.EventToolUse, "shell")
	notify(`{"sessionUpdate":"tool_call_update","toolCallId":"opaque-read","status":"in_progress","content":[{"type":"content","content":{"type":"text","text":"reading"}}]}`)
	check(core.EventToolResult, "read")
	// A title-only update refreshes the same tool without renaming its category.
	notify(`{"sessionUpdate":"tool_call_update","toolCallId":"opaque-read","title":"read README"}`)
	check(core.EventToolResult, "read")
	notify(`{"sessionUpdate":"tool_call_update","toolCallId":"opaque-shell","status":"failed","content":[{"type":"content","content":{"type":"text","text":"failed"}}]}`)
	check(core.EventToolResult, "shell")
	notify(`{"sessionUpdate":"tool_call_update","toolCallId":"opaque-read","status":"completed","content":[{"type":"content","content":{"type":"text","text":"file contents"}}]}`)
	check(core.EventToolResult, "read")
	// A missing initial call must never expose the opaque ID as a label.
	notify(`{"sessionUpdate":"tool_call_update","toolCallId":"unknown-opaque","status":"failed"}`)
	check(core.EventToolResult, "tool")
}

func TestToolCallNames_KindFallbackSessionIsolationAndCleanup(t *testing.T) {
	s := &acpSession{acpSessID: "s1"}
	resolve := func(params, want string) {
		t.Helper()
		if got := s.resolveToolCallDisplay(json.RawMessage(params)).name; got != want {
			t.Fatalf("name = %q, want %q", got, want)
		}
	}
	resolve(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c1","kind":"read"}}`, "read")
	resolve(`{"sessionId":"s2","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}}`, "")
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"in_progress"}}`, "read")
	// Even terminal notifications without result content must discard the name.
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}}`, "read")
	if len(s.toolDisplayByID) != 0 {
		t.Fatalf("completed call remains cached: %+v", s.toolDisplayByID)
	}
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}}`, "")
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","title":"shell","status":"pending"}}`, "shell")
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}}`, "shell")
	if len(s.toolDisplayByID) != 0 {
		t.Fatalf("failed call remains cached: %+v", s.toolDisplayByID)
	}
}

func TestToolCallNames_BoundsIncompleteCalls(t *testing.T) {
	s := &acpSession{}
	for i := 0; i <= toolCallCacheMaxEntries; i++ {
		params := json.RawMessage(fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c%d","title":"read"}}`, i))
		if got := s.resolveToolCallDisplay(params).name; got != "read" {
			t.Fatalf("name = %q", got)
		}
		if len(s.toolDisplayByID) > toolCallCacheMaxEntries {
			t.Fatalf("cache has %d entries, limit %d", len(s.toolDisplayByID), toolCallCacheMaxEntries)
		}
	}
	// The newest call must survive eviction.
	params := json.RawMessage(fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c%d","status":"completed"}}`, toolCallCacheMaxEntries))
	if got := s.resolveToolCallDisplay(params).name; got != "read" {
		t.Fatalf("newest call name = %q, want read", got)
	}
}

func TestACPToolDisplayNormalization(t *testing.T) {
	tests := []struct {
		name, kind, title, raw, wantName, wantInput string
	}{
		{"command title", "execute", "cd /tmp && ls -la", "", "shell", "cd /tmp && ls -la"},
		{"structured shell", "execute", "Bash", `{"command":"pwd","description":"inspect cwd"}`, "shell", "pwd"},
		{"command alias", "other", "Bash", `{"cmd":"ls -la"}`, "Bash", "ls -la"},
		{"read path", "read", "Read /tmp/test.txt", `{"path":"/tmp/test.txt"}`, "read", "/tmp/test.txt"},
		{"unknown descriptive title", "other", "custom operation with a long description", "", "tool", "custom operation with a long description"},
		{"unknown simple tool", "other", "custom_tool", "", "custom_tool", ""},
		{"search category", "search", "Find configuration", "", "lookup", "Find configuration"},
		{"missing all fields", "", "", "", "tool", ""},
		{"raw string", "execute", "Run command", `"pwd"`, "shell", "pwd"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := acpToolName(tc.kind, tc.title); got != tc.wantName {
				t.Fatalf("name = %q, want %q", got, tc.wantName)
			}
			if got, _ := acpToolDisplayInput(acpToolName(tc.kind, tc.title), tc.title, json.RawMessage(tc.raw)); got != tc.wantInput {
				t.Fatalf("input = %q, want %q", got, tc.wantInput)
			}
		})
	}
}

func TestACPToolUpdateCarriesStableIDAndPartialFields(t *testing.T) {
	s := &acpSession{ctx: context.Background(), events: make(chan core.Event, 8), toolInputByID: make(map[string]string)}
	send := func(update string) core.Event {
		t.Helper()
		s.onNotification("session/update", json.RawMessage(`{"sessionId":"s1","update":`+update+`}`))
		select {
		case ev := <-s.events:
			return ev
		default:
			t.Fatal("missing event")
			return core.Event{}
		}
	}
	start := send(`{"sessionUpdate":"tool_call","toolCallId":"c1","kind":"execute","title":"Bash","status":"pending"}`)
	if start.Type != core.EventToolUse || start.ToolCallID != "c1" || start.ToolName != "shell" || start.SessionID != "s1" {
		t.Fatalf("unexpected start: %+v", start)
	}
	update := send(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","title":"cd /tmp && ls -la","status":"in_progress","rawInput":{"command":"cd /tmp && ls -la"}}`)
	if update.Type != core.EventToolResult || update.ToolCallID != "c1" || update.ToolName != "shell" || update.ToolInput != "cd /tmp && ls -la" || update.ToolStatus != "in_progress" {
		t.Fatalf("unexpected update: %+v", update)
	}
	short := send(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","title":"pwd"}`)
	if short.ToolName != "shell" || short.ToolInput != "cd /tmp && ls -la" || short.ToolCallID != "c1" {
		t.Fatalf("title update replaced the original command: %+v", short)
	}
	done := send(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
	if done.Type != core.EventToolResult || done.ToolCallID != "c1" || done.ToolName != "shell" || done.ToolStatus != "completed" || done.Content != "" {
		t.Fatalf("unexpected completion: %+v", done)
	}
}

func TestACPToolInputProvenance(t *testing.T) {
	cases := []struct {
		kind, name, title, raw, wantName, wantText string
		wantKind                                   core.ToolInputKind
	}{
		{"execute", "terminal", "Checking files", `{"command":"cat <<'EOF'\na\nEOF"}`, "shell", "cat <<'EOF'\na\nEOF", core.ToolInputCommand},
		{"execute", "terminal", "Checking files", `{}`, "shell", "Checking files", core.ToolInputDescription},
		{"other", "delegate_task", "Delegate work", `{"params":{"task":"Inspect paths"}}`, "delegate_task", "Inspect paths", core.ToolInputDetail},
		{"other", "task", "task", `{"unexpected":{"payload":"not for display"}}`, "task", "", core.ToolInputDescription},
		{"read", "read_file", "Reading", `{"path":"notes.md","command":"ignore me"}`, "read", "notes.md", core.ToolInputDetail},
	}
	for _, tc := range cases {
		frame, err := json.Marshal(map[string]any{"toolCallId": "c1", "kind": tc.kind, "name": tc.name, "title": tc.title, "rawInput": json.RawMessage(tc.raw)})
		if err != nil {
			t.Fatal(err)
		}
		ev := mapToolCall("s", frame, "")
		if len(ev) != 1 || ev[0].ToolName != tc.wantName || ev[0].ToolInput != tc.wantText || ev[0].ToolInputKind != tc.wantKind {
			t.Fatalf("unexpected tool event for %s/%s: %+v", tc.kind, tc.name, ev)
		}
	}
}

func TestACPToolInputBeforeCategory(t *testing.T) {
	s := &acpSession{ctx: context.Background(), events: make(chan core.Event, 8), toolInputByID: make(map[string]string)}
	send := func(session, body string) core.Event {
		t.Helper()
		s.onNotification("session/update", json.RawMessage(`{"sessionId":"`+session+`","update":`+body+`}`))
		select {
		case ev := <-s.events:
			return ev
		default:
			t.Fatal("missing event")
			return core.Event{}
		}
	}
	first := send("s1", `{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Inspecting files","rawInput":{"command":"echo 'done'"}}`)
	if first.ToolInputKind != core.ToolInputDescription {
		t.Fatalf("input was guessed: %+v", first)
	}
	other := send("s2", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","kind":"execute","status":"in_progress"}`)
	if other.ToolInput != "" {
		t.Fatalf("other session inherited input: %+v", other)
	}
	merged := send("s1", `{"sessionUpdate":"tool_call_update","toolCallId":"c1","kind":"execute","status":"in_progress","rawInput":null}`)
	if merged.ToolInput != "echo 'done'" || merged.ToolInputKind != core.ToolInputCommand {
		t.Fatalf("input not recovered: %+v", merged)
	}
}
