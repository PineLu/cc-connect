package core

import "testing"

func TestRichToolDisplayKeepsStructuredInputAcrossACPUpdates(t *testing.T) {
	const command = "git status"
	start := Event{Type: EventToolUse, ToolName: "shell", SessionID: "s", ToolCallID: "c", ToolInput: "Checking changes", ToolInputKind: ToolInputDescription}
	steps := appendRichToolUse(nil, start, 100, nil)
	update := Event{Type: EventToolResult, ToolName: "shell", SessionID: "s", ToolCallID: "c", ToolInput: command, ToolInputKind: ToolInputCommand, ToolStatus: "in_progress"}
	steps = mergeRichToolResult(steps, update, "", 100)
	update.ToolInput, update.ToolInputKind, update.ToolStatus = "Done checking", ToolInputDescription, "completed"
	steps = mergeRichToolResult(steps, update, "", 100)
	if len(steps) != 1 || steps[0].Summary != command || !steps[0].Done {
		t.Fatalf("lost command or status: %+v", steps)
	}
}
