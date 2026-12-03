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
		if got := s.resolveToolCallName(json.RawMessage(params)); got != want {
			t.Fatalf("name = %q, want %q", got, want)
		}
	}
	resolve(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c1","kind":"read"}}`, "read")
	resolve(`{"sessionId":"s2","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}}`, "")
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"in_progress"}}`, "read")
	// Even terminal notifications without result content must discard the name.
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}}`, "read")
	if len(s.toolNameByID) != 0 {
		t.Fatalf("completed call remains cached: %+v", s.toolNameByID)
	}
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}}`, "")
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","title":"shell","status":"pending"}}`, "shell")
	resolve(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"failed"}}`, "shell")
	if len(s.toolNameByID) != 0 {
		t.Fatalf("failed call remains cached: %+v", s.toolNameByID)
	}
}

func TestToolCallNames_BoundsIncompleteCalls(t *testing.T) {
	s := &acpSession{}
	for i := 0; i <= toolNameCacheMaxEntries; i++ {
		params := json.RawMessage(fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call","toolCallId":"c%d","title":"read"}}`, i))
		if got := s.resolveToolCallName(params); got != "read" {
			t.Fatalf("name = %q", got)
		}
		if len(s.toolNameByID) > toolNameCacheMaxEntries {
			t.Fatalf("cache has %d entries, limit %d", len(s.toolNameByID), toolNameCacheMaxEntries)
		}
	}
	// The newest call must survive eviction.
	params := json.RawMessage(fmt.Sprintf(`{"update":{"sessionUpdate":"tool_call_update","toolCallId":"c%d","status":"completed"}}`, toolNameCacheMaxEntries))
	if got := s.resolveToolCallName(params); got != "read" {
		t.Fatalf("newest call name = %q, want read", got)
	}
}

func TestACPToolDisplayNormalization(t *testing.T) {
	tests := []struct {
		name, kind, title, raw, wantName, wantInput string
	}{
		{"command title", "execute", "cd /tmp && ls -la", "", "shell", "cd /tmp && ls -la"},
		{"structured shell", "execute", "Bash", `{"command":"pwd","description":"inspect cwd"}`, "shell", "pwd\n# inspect cwd"},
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
			if got := acpToolDisplayInput(acpToolName(tc.kind, tc.title), tc.title, json.RawMessage(tc.raw)); got != tc.wantInput {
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
	if short.ToolName != "shell" || short.ToolInput != "pwd" || short.ToolCallID != "c1" {
		t.Fatalf("short command title lost its category or detail: %+v", short)
	}
	done := send(`{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed"}`)
	if done.Type != core.EventToolResult || done.ToolCallID != "c1" || done.ToolName != "shell" || done.ToolStatus != "completed" || done.Content != "" {
		t.Fatalf("unexpected completion: %+v", done)
	}
}
