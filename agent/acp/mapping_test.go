package acp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestMapSessionUpdate_agentMessageChunk(t *testing.T) {
	params := json.RawMessage(`{
		"sessionId": "s1",
		"update": {
			"sessionUpdate": "agent_message_chunk",
			"content": {"type": "text", "text": "hello"}
		}
	}`)
	evs := mapSessionUpdate("", params, "")
	if len(evs) != 1 || evs[0].Type != core.EventText || evs[0].Content != "hello" {
		t.Fatalf("got %+v", evs)
	}
}

func TestMapSessionUpdate_agentMessageChunk_AlternativeFormats(t *testing.T) {
	tests := []struct {
		name   string
		params string
		want   string
	}{
		{
			name: "standard format with type",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "agent_message_chunk",
					"content": {"type": "text", "text": "hello world"}
				}
			}`,
			want: "hello world",
		},
		{
			name: "content.text without type",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "agent_message_chunk",
					"content": {"text": "alt format 1"}
				}
			}`,
			want: "alt format 1",
		},
		{
			name: "top-level text field",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "agent_message_chunk",
					"text": "alt format 2"
				}
			}`,
			want: "alt format 2",
		},
		{
			name: "content as string",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "agent_message_chunk",
					"content": "alt format 3"
				}
			}`,
			want: "alt format 3",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evs := mapSessionUpdate("", json.RawMessage(tt.params), "")
			if len(evs) != 1 {
				t.Fatalf("expected 1 event, got %d", len(evs))
			}
			if evs[0].Type != core.EventText {
				t.Fatalf("expected EventText, got %v", evs[0].Type)
			}
			if evs[0].Content != tt.want {
				t.Fatalf("content = %q, want %q", evs[0].Content, tt.want)
			}
		})
	}
}

func TestMapSessionUpdate_FallbackTextExtraction(t *testing.T) {
	tests := []struct {
		name   string
		params string
		want   string
	}{
		{
			name: "message_chunk vendor extension",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "message_chunk",
					"text": "vendor text"
				}
			}`,
			want: "vendor text",
		},
		{
			name: "response vendor extension",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "response",
					"message": "vendor message"
				}
			}`,
			want: "vendor message",
		},
		{
			name: "unknown kind with content.text",
			params: `{
				"sessionId": "s1",
				"update": {
					"sessionUpdate": "custom_output",
					"content": {"text": "fallback text"}
				}
			}`,
			want: "fallback text",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			evs := mapSessionUpdate("", json.RawMessage(tt.params), "")
			if len(evs) != 1 {
				t.Fatalf("expected 1 event, got %d", len(evs))
			}
			if evs[0].Type != core.EventText {
				t.Fatalf("expected EventText, got %v", evs[0].Type)
			}
			if evs[0].Content != tt.want {
				t.Fatalf("content = %q, want %q", evs[0].Content, tt.want)
			}
		})
	}
}

func TestMapSessionUpdate_toolCallUpdate_inProgress(t *testing.T) {
	params := json.RawMessage(`{
		"sessionId": "s1",
		"update": {
			"sessionUpdate": "tool_call_update",
			"toolCallId": "c1",
			"title": "Run",
			"status": "in_progress",
			"content": [
				{"type": "content", "content": {"type": "text", "text": "partial output"}}
			]
		}
	}`)
	evs := mapSessionUpdate("", params, "")
	if len(evs) != 1 || evs[0].Type != core.EventToolResult || evs[0].ToolName != "Run" {
		t.Fatalf("got %+v", evs)
	}
}

func TestMapSessionUpdate_reasoningChunk(t *testing.T) {
	params := json.RawMessage(`{
		"sessionId": "s1",
		"update": {
			"sessionUpdate": "reasoning_chunk",
			"content": {"type": "text", "text": "step 1"}
		}
	}`)
	evs := mapSessionUpdate("", params, "")
	if len(evs) != 1 || evs[0].Type != core.EventThinking || evs[0].Content != "step 1" {
		t.Fatalf("got %+v", evs)
	}
}

// TestMapSessionUpdate_agentThoughtChunk is a regression test for Hermes, which
// emits reasoning as "agent_thought_chunk" (thought, not the "agent_thinking_chunk"
// spelling the fallback originally listed). It MUST map to EventThinking so the
// display.thinking_messages=false switch can suppress it; before the fix it fell
// through to the generic-text branch and leaked into IM as a normal answer.
func TestMapSessionUpdate_agentThoughtChunk(t *testing.T) {
	cases := []string{"agent_thought_chunk", "thought_chunk", "thought"}
	for _, kind := range cases {
		params := json.RawMessage(`{
			"sessionId": "s1",
			"update": {
				"sessionUpdate": "` + kind + `",
				"content": {"type": "text", "text": "internal reasoning"}
			}
		}`)
		evs := mapSessionUpdate("", params, "")
		if len(evs) != 1 {
			t.Fatalf("%s: expected 1 event, got %+v", kind, evs)
		}
		if evs[0].Type != core.EventThinking {
			t.Fatalf("%s: expected EventThinking, got %v (content would leak to IM)", kind, evs[0].Type)
		}
		if evs[0].Content != "internal reasoning" {
			t.Fatalf("%s: unexpected content %q", kind, evs[0].Content)
		}
	}
}

func TestMapSessionUpdate_toolCall(t *testing.T) {
	params := json.RawMessage(`{
		"sessionId": "s1",
		"update": {
			"sessionUpdate": "tool_call",
			"toolCallId": "c1",
			"title": "Read file",
			"kind": "read",
			"status": "pending"
		}
	}`)
	evs := mapSessionUpdate("", params, "")
	if len(evs) != 1 || evs[0].Type != core.EventToolUse || evs[0].ToolName != "read" {
		t.Fatalf("got %+v", evs)
	}
}

func TestMapSessionUpdate_ACPToolCallUpdatesDoNotIncreaseUseCount(t *testing.T) {
	payloads := []string{
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","title":"Bash","status":"pending"}}`,
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","title":"Bash","status":"in_progress","content":[{"type":"content","content":{"type":"text","text":"partial"}}]}}`,
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","title":"Bash","status":"completed","content":[{"type":"content","content":{"type":"text","text":"done"}}]}}`,
		`{"sessionId":"s1","update":{"sessionUpdate":"tool_call","toolCallId":"c2","title":"Read","status":"pending"}}`,
	}
	uses := 0
	for _, payload := range payloads {
		for _, ev := range mapSessionUpdate("", json.RawMessage(payload), "") {
			if ev.Type == core.EventToolUse {
				uses++
			}
		}
	}
	if uses != 2 {
		t.Fatalf("2 calls with multiple updates must count twice, got %d", uses)
	}
}

func TestPickPermissionOptionID(t *testing.T) {
	opts := []permissionOption{
		{OptionID: "a", Kind: "allow_once"},
		{OptionID: "r", Kind: "reject_once"},
	}
	if pickPermissionOptionID(true, opts) != "a" {
		t.Fatal("allow")
	}
	if pickPermissionOptionID(false, opts) != "r" {
		t.Fatal("deny")
	}
}

func TestBuildPermissionResult(t *testing.T) {
	allow := buildPermissionResult(true, "opt1")
	if allow["outcome"].(map[string]any)["optionId"] != "opt1" {
		t.Fatalf("%v", allow)
	}
	denySel := buildPermissionResult(false, "rej")
	if denySel["outcome"].(map[string]any)["optionId"] != "rej" {
		t.Fatalf("%v", denySel)
	}
	cancel := buildPermissionResult(false, "")
	if cancel["outcome"].(map[string]any)["outcome"] != "cancelled" {
		t.Fatalf("%v", cancel)
	}
}

func TestMapSessionUpdate_toolCall_withRawInput(t *testing.T) {
	params := json.RawMessage(`{
		"sessionId": "s1",
		"update": {
			"sessionUpdate": "tool_call",
			"toolCallId": "c1",
			"title": "Bash",
			"kind": "bash",
			"status": "pending",
			"rawInput": {"command": "ls -la /tmp"}
		}
	}`)
	evs := mapSessionUpdate("", params, "")
	if len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d", len(evs))
	}
	if evs[0].Type != core.EventToolUse {
		t.Fatalf("expected EventToolUse, got %s", evs[0].Type)
	}
	if evs[0].ToolInput != "ls -la /tmp" {
		t.Fatalf("expected tool input 'ls -la /tmp', got %q", evs[0].ToolInput)
	}
}

func TestSummarizeACPToolInput(t *testing.T) {
	tests := []struct {
		name string
		kind string
		raw  string
		want string
	}{
		{
			name: "bash command",
			kind: "bash",
			raw:  `{"command": "echo hello"}`,
			want: "echo hello",
		},
		{
			name: "read file",
			kind: "read",
			raw:  `{"file_path": "/tmp/test.txt"}`,
			want: "/tmp/test.txt",
		},
		{
			name: "empty raw",
			kind: "bash",
			raw:  "",
			want: "",
		},
		{
			name: "unknown kind falls back to formatted JSON",
			kind: "unknown_tool",
			raw:  `{"key": "value"}`,
			want: "{\n  \"key\": \"value\"\n}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var raw json.RawMessage
			if tt.raw != "" {
				raw = json.RawMessage(tt.raw)
			}
			got := summarizeACPToolInput(tt.kind, raw)
			if got != tt.want {
				t.Errorf("summarizeACPToolInput(%q, %s) = %q, want %q", tt.kind, tt.raw, got, tt.want)
			}
		})
	}
}

func TestMapSessionUpdate_ParallelFailureOutOfOrder(t *testing.T) {
	payloads := []string{
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"a","title":"Bash","kind":"execute","status":"pending"}}`,
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"b","title":"Bash","kind":"execute","status":"in_progress"}}`,
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"b","status":"failed","content":[{"type":"content","content":{"type":"text","text":"failure-b"}}]}}`,
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"in_progress"}}`,
	}
	for i, raw := range payloads {
		evs := mapSessionUpdate("", json.RawMessage(raw), "")
		ids := []string{"a", "b", "b", "a"}
		statuses := []string{"pending", "in_progress", "failed", "in_progress"}
		if len(evs) != 1 || evs[0].SessionID != "s" || evs[0].ToolCallID != ids[i] || evs[0].ToolStatus != statuses[i] {
			t.Fatalf("event %d: %+v", i, evs)
		}
	}
}

func TestACPCommandRawOutputOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, tool, status, text, wantStatus string
		wantOutcome                          int // -1 unknown, 0 failed, 1 success
		wantExit                             int
		wantFinished                         bool
	}{
		{"observed successful shell", "shell", "completed", "Stdout: CC_PROBE_OK\nStderr: (empty)\nExit Code: 0\nSignal: (none)", "completed", 1, 0, true},
		{"observed failed shell", "shell", "completed", "Stdout: CC_PROBE_FAIL\nStderr: (empty)\nExit Code: 7\nSignal: (none)", "failed", 0, 7, true},
		{"Bash alias and CRLF", "Bash", "completed", "Stdout: fail\r\nStderr: (empty)\r\nExit Code: 7\r\nSignal: (none)", "failed", 0, 7, true},
		{"background result", "shell", "completed", "Status: Running in background with task_id: probe\nThe command is still running.", "unknown", -1, 0, true},
		{"error words in successful stdout", "shell", "completed", "Stdout: error Exit Code: 7\nStderr: (empty)\nExit Code: 0\nSignal: (none)", "completed", 1, 0, true},
		{"missing footer", "shell", "completed", "Stdout: Exit Code: 7\nStderr: (empty)", "unknown", -1, 0, true},
		{"malformed footer", "shell", "completed", "Stdout: error\nStderr: (empty)\nExit Code: invalid\nSignal: (none)", "unknown", -1, 0, true},
		{"signaled shell", "shell", "completed", "Stdout: (empty)\nStderr: (empty)\nExit Code: 0\nSignal: SIGTERM", "failed", 0, 0, true},
		{"explicit failed wins", "shell", "failed", "Stdout: output\nStderr: (empty)\nExit Code: 0\nSignal: (none)", "failed", 0, 0, true},
		{"partial output cannot finish", "shell", "in_progress", "Stdout: partial\nStderr: (empty)\nExit Code: 7\nSignal: (none)", "in_progress", -1, 0, false},
		{"non-shell content not parsed", "read", "completed", "Stdout: file content\nStderr: (empty)\nExit Code: 7\nSignal: (none)", "completed", -1, 0, false},
		{"long error keeps exit metadata", "shell", "completed", "Stdout: " + strings.Repeat("错误", 600) + "\nStderr: (empty)\nExit Code: 7\nSignal: (none)", "failed", 0, 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"sessionId": "s1", "update": map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "c1", "status": tc.status, "rawOutput": map[string]string{"type": "text", "text": tc.text}}})
			if err != nil {
				t.Fatal(err)
			}
			evs := mapSessionUpdate("", raw, tc.tool)
			if len(evs) != 1 {
				t.Fatalf("events: %+v", evs)
			}
			ev := evs[0]
			if ev.ToolStatus != tc.wantStatus || ev.ToolFinished != tc.wantFinished || ev.ToolCallID != "c1" || ev.SessionID != "s1" {
				t.Fatalf("incorrect lifecycle: %+v", ev)
			}
			if tc.wantOutcome < 0 {
				if ev.ToolSuccess != nil || ev.ToolExitCode != nil {
					t.Fatalf("invented outcome: %+v", ev)
				}
			} else {
				if ev.ToolSuccess == nil || *ev.ToolSuccess != (tc.wantOutcome == 1) || ev.ToolExitCode == nil || *ev.ToolExitCode != tc.wantExit {
					t.Fatalf("incorrect outcome: %+v", ev)
				}
				if tc.wantOutcome == 0 && !strings.HasPrefix(ev.Content, "Exit Code: ") {
					t.Fatalf("missing error summary: %+v", ev)
				}
			}
		})
	}
}

func TestACPCommandRawOutputParallelNotifications(t *testing.T) {
	s := &acpSession{ctx: context.Background(), events: make(chan core.Event, 16), toolInputByID: make(map[string]string)}
	notify := func(update string) core.Event {
		t.Helper()
		s.onNotification("session/update", json.RawMessage(`{"sessionId":"s1","update":`+update+`}`))
		select {
		case ev := <-s.events:
			return ev
		default:
			t.Fatal("missing tool event")
			return core.Event{}
		}
	}
	notify(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"other","title":"Bash","status":"in_progress","rawInput":{}}`)
	notify(`{"sessionUpdate":"tool_call","toolCallId":"b","kind":"other","title":"Bash","status":"in_progress","rawInput":{}}`)
	notify(`{"sessionUpdate":"tool_call","toolCallId":"a","kind":"execute","title":"printf OK","status":"pending","rawInput":{"command":"printf OK"}}`)
	notify(`{"sessionUpdate":"tool_call","toolCallId":"b","kind":"execute","title":"exit 7","status":"pending","rawInput":{"command":"exit 7"}}`)
	failed := notify(`{"sessionUpdate":"tool_call_update","toolCallId":"b","status":"completed","rawOutput":{"type":"text","text":"Stdout: FAIL\nStderr: (empty)\nExit Code: 7\nSignal: (none)"}}`)
	if failed.ToolCallID != "b" || failed.ToolName != "shell" || failed.ToolStatus != "failed" || failed.ToolSuccess == nil || *failed.ToolSuccess || failed.ToolExitCode == nil || *failed.ToolExitCode != 7 {
		t.Fatalf("failed result misclassified: %+v", failed)
	}
	success := notify(`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed","rawOutput":{"type":"text","text":"Stdout: OK\nStderr: (empty)\nExit Code: 0\nSignal: (none)"}}`)
	if success.ToolCallID != "a" || success.ToolName != "shell" || success.ToolStatus != "completed" || success.ToolSuccess == nil || !*success.ToolSuccess {
		t.Fatalf("success result misclassified: %+v", success)
	}
	legacy := mapSessionUpdate("", json.RawMessage(`{"sessionId":"s1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed"}}`), "shell")
	if len(legacy) != 1 || legacy[0].ToolStatus != "completed" {
		t.Fatalf("standard ACP without the vendor envelope regressed: %+v", legacy)
	}
}
