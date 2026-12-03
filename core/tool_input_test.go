package core

import (
	"strings"
	"testing"
	"time"
)

func TestFormatToolInputTodoWrite(t *testing.T) {
	raw := `{"todos":[{"content":"plan","status":"pending"},{"content":"build","status":"in_progress"},{"content":"verify","status":"completed"}]}`
	got := formatToolInput("TodoWrite", raw)
	for _, want := range []string{"⬜ plan", "🔄 build", "✅ verify"} {
		if !strings.Contains(got, want) {
			t.Errorf("formatted input %q missing %q", got, want)
		}
	}
	if strings.Contains(got, `"todos"`) {
		t.Errorf("formatted input contains raw JSON: %q", got)
	}
}

func TestFormatToolInputTodoWriteFallback(t *testing.T) {
	for _, tc := range []struct{ name, input string }{
		{"TodoWrite", `{broken`},
		{"Bash", `echo hi`},
	} {
		if got := formatToolInput(tc.name, tc.input); got != tc.input {
			t.Errorf("formatToolInput(%q, %q) = %q", tc.name, tc.input, got)
		}
	}
}

func TestTodoWriteStepReplacesPreviousList(t *testing.T) {
	steps := appendToolStep(nil, "TodoWrite", "⬜ first")
	steps = appendToolStep(steps, "Bash", "echo hi")
	steps = appendToolStep(steps, "TodoWrite", "✅ first")
	if len(steps) != 2 || steps[0].Summary != "✅ first" || steps[1].Name != "Bash" {
		t.Fatalf("latest checklist should replace prior TodoWrite step: %+v", steps)
	}
}

func TestTodoWriteSummaryRespectsToolLimit(t *testing.T) {
	raw := `{"todos":[{"content":"` + strings.Repeat("长", 100) + `","status":"pending"}]}`
	formatted := truncateIf(formatToolInput("TodoWrite", raw), 25)
	if strings.Contains(formatted, `"todos"`) || len([]rune(formatted)) > 28 || !strings.HasPrefix(formatted, "⬜") {
		t.Fatalf("checklist summary not bounded and readable: %q", formatted)
	}
}

func TestTodoWriteResultCreatesReadableRichStep(t *testing.T) {
	raw := `{"todos":[{"content":"ship","status":"completed"}]}`
	steps := mergeRichToolResult(nil, Event{ToolName: "TodoWrite", ToolInput: raw}, "", 100)
	if len(steps) != 1 || steps[0].Summary != "✅ ship" {
		t.Fatalf("rich card should show checklist: %+v", steps)
	}
}

func TestTodoWriteLegacyProgressShowsChecklist(t *testing.T) {
	p := &stubPlatformEngine{n: "test"}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{Mode: "full", ToolMessages: true, ToolMaxLen: 500})
	key := "test:todo-progress"
	session := e.sessions.GetOrCreateActive(key)
	agentSession := newControllableSession("todo-session")
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state
	agentSession.events <- Event{Type: EventToolUse, ToolName: "TodoWrite", ToolInput: `{"todos":[{"content":"plan","status":"pending"},{"content":"ship","status":"completed"}]}`}
	agentSession.events <- Event{Type: EventResult, Content: "done", Done: true}
	e.processInteractiveEvents(state, session, e.sessions, key, "message-1", time.Now(), nil, nil, state.replyCtx, 0)
	sent := strings.Join(p.getSent(), "\n")
	if !strings.Contains(sent, "⬜ plan") || !strings.Contains(sent, "✅ ship") || strings.Contains(sent, `"todos"`) {
		t.Fatalf("progress should contain readable checklist, got %q", sent)
	}
}

func TestMergeRichACPToolResultBySessionAndID(t *testing.T) {
	steps := []ToolStep{
		{Kind: ToolStepKindTool, Name: "shell", ToolCallID: "c1", ToolSessionID: "s1", Summary: "first"},
		{Kind: ToolStepKindTool, Name: "shell", ToolCallID: "c2", ToolSessionID: "s1", Summary: "second"},
		{Kind: ToolStepKindTool, Name: "shell", ToolCallID: "c1", ToolSessionID: "s2", Summary: "other session"},
	}
	update := Event{Type: EventToolResult, ToolName: "shell", ToolCallID: "c1", SessionID: "s1", ToolInput: "cd /tmp && ls -la", ToolStatus: "in_progress"}
	steps = mergeRichToolResult(steps, update, "partial", 10)
	if len(steps) != 3 || steps[0].Summary != "cd /tmp &&..." || steps[0].Done || steps[0].Result != "partial" {
		t.Fatalf("wrong first update: %+v", steps)
	}
	if steps[1].Summary != "second" || steps[2].Summary != "other session" || steps[1].Result != "" || steps[2].Result != "" {
		t.Fatalf("same-name or same-ID foreign session modified: %+v", steps)
	}
	update.ToolInput, update.ToolStatus = "", "completed"
	steps = mergeRichToolResult(steps, update, "", 10)
	if len(steps) != 3 || !steps[0].Done || steps[0].Result != "partial" || steps[0].Summary != "cd /tmp &&..." {
		t.Fatalf("completion lost prior fields: %+v", steps)
	}
	steps = mergeRichToolResult(steps, Event{ToolCallID: "unknown", SessionID: "s1", ToolName: "tool", ToolStatus: "completed"}, "", 10)
	if len(steps) != 3 {
		t.Fatalf("orphan status created a tool row: %+v", steps)
	}
}

func TestACPToolRichCardKeepsOneRowPerCall(t *testing.T) {
	p := &stoppedCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: true, ToolMaxLen: 10})
	e.SetReplyFooterEnabled(true)
	e.SetShowContextIndicator(true)
	e.SetFooterTemplate("{{.ToolCallsText}}")
	key := "feishu:acp-tool-id"
	sess := e.sessions.GetOrCreateActive(key)
	as := newControllableSession("acp-tool-id")
	as.events = make(chan Event, 16)
	state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state
	for _, ev := range []Event{
		{Type: EventToolUse, SessionID: "s", ToolCallID: "c1", ToolName: "shell", ToolInput: "Bash", ToolStatus: "pending"},
		{Type: EventToolUse, SessionID: "s", ToolCallID: "c2", ToolName: "shell", ToolInput: "pwd"},
		{Type: EventToolResult, SessionID: "s", ToolCallID: "c1", ToolName: "shell", ToolInput: "cd /tmp && ls -la", ToolStatus: "in_progress", Content: "long result text"},
		{Type: EventToolResult, SessionID: "s", ToolCallID: "c2", ToolName: "shell", ToolStatus: "completed", Content: "/tmp"},
		{Type: EventToolUse, SessionID: "s", ToolCallID: "c1", ToolName: "shell", ToolInput: "cd /tmp && ls -la", ToolStatus: "completed"},
		{Type: EventToolUse, SessionID: "s", ToolCallID: "c2", ToolName: "shell", ToolInput: "pwd", ToolStatus: "completed"},
		{Type: EventToolResult, SessionID: "s", ToolCallID: "c1", ToolName: "shell", ToolStatus: "in_progress"},
		{Type: EventText, Content: "done"},
		{Type: EventResult, Content: "done", Done: true},
	} {
		as.events <- ev
	}
	e.processInteractiveEvents(state, sess, e.sessions, key, "m", time.Now(), nil, nil, state.replyCtx, 0)
	_, _, updates, _ := p.snapshot()
	if len(updates) == 0 {
		t.Fatal("no rich card updates")
	}
	final := updates[len(updates)-1]
	for _, want := range []string{"status=done", "Summary:cd /tmp &&...", "Result:long resul...", "Summary:pwd", "Result:/tmp", "tools 2"} {
		if !strings.Contains(final, want) {
			t.Fatalf("missing %q in %q", want, final)
		}
	}
	if strings.Count(final, "ToolCallID:") != 2 || strings.Count(final, "Status:completed") != 2 || strings.Contains(final, "ls -la") || strings.Contains(final, "result text") {
		t.Fatalf("duplicate or unbounded tool row: %q", final)
	}
}
