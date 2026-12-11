package core

import (
	"testing"
	"time"
)

func TestRichToolTimingScopedResults(t *testing.T) {
	at := time.Now()
	first := Event{Type: EventToolUse, ToolCallID: "a", SessionID: "s", ToolName: "shell", ToolStatus: "pending", ToolObservedAt: at}
	second := Event{Type: EventToolUse, ToolCallID: "b", SessionID: "s", ToolName: "shell", ToolObservedAt: at.Add(time.Second)}
	steps := appendRichToolUse(nil, first, 100, nil)
	steps = appendRichToolUse(steps, second, 100, nil)
	if !steps[0].StartedAt.IsZero() {
		t.Fatal("pending is not execution start")
	}
	first.Type = EventToolResult
	first.ToolStatus = "in_progress"
	first.ToolObservedAt = at.Add(2 * time.Second)
	steps = mergeRichToolResult(steps, first, "", 100)
	no := false
	first.ToolStatus = "failed"
	first.ToolSuccess = &no
	first.ToolObservedAt = at.Add(5 * time.Second)
	steps = mergeRichToolResult(steps, first, "failure", 100)
	if !steps[0].Done || steps[0].Status != "failed" || steps[0].FinishedAt.Sub(steps[0].StartedAt) != 3*time.Second || steps[1].Done {
		t.Fatalf("bad result: %+v", steps)
	}
	yes := true
	first.ToolStatus = "completed"
	first.ToolSuccess = &yes
	first.ToolObservedAt = at.Add(9 * time.Second)
	steps = mergeRichToolResult(steps, first, "late success", 100)
	first.ToolStatus = "in_progress"
	first.ToolSuccess = nil
	first.ToolObservedAt = at.Add(10 * time.Second)
	steps = mergeRichToolResult(steps, first, "", 100)
	if steps[0].Status != "failed" || steps[0].Result != "failure" || steps[0].FinishedAt.Sub(steps[0].StartedAt) != 3*time.Second {
		t.Fatalf("terminal evidence overwritten: %+v", steps)
	}
	second.Type = EventToolResult
	second.ToolFinished = true
	second.ToolSuccess = &yes
	second.ToolObservedAt = at.Add(6 * time.Second)
	steps = mergeRichToolResult(steps, second, "done", 100)
	if !steps[1].Done || steps[1].Success == nil || !*steps[1].Success || steps[1].FinishedAt.Sub(steps[1].StartedAt) != 5*time.Second {
		t.Fatalf("second call misassociated: %+v", steps)
	}
}

func TestRichToolTimingMissingIDAndStart(t *testing.T) {
	at := time.Now()
	event := Event{Type: EventToolUse, ToolName: "Bash", ToolObservedAt: at}
	steps := appendRichToolUse(nil, event, 100, nil)
	steps = appendRichToolUse(steps, event, 100, nil)
	yes := true
	result := Event{Type: EventToolResult, ToolName: "Bash", ToolSuccess: &yes, ToolObservedAt: at.Add(time.Second)}
	steps = mergeRichToolResult(steps, result, "output", 100)
	if len(steps) != 2 || steps[0].Done || steps[1].Done {
		t.Fatalf("ambiguous result attached: %+v", steps)
	}
	result.ToolCallID = "orphan"
	result.SessionID = "s"
	steps = mergeRichToolResult(steps, result, "output", 100)
	if len(steps) != 3 || !steps[2].StartedAt.IsZero() || steps[2].FinishedAt.IsZero() {
		t.Fatalf("orphan time invented: %+v", steps)
	}
}

func TestRichToolProvisionalOutcomeCannotCompleteCall(t *testing.T) {
	at := time.Now()
	yes, zero := true, 0
	use := Event{Type: EventToolUse, ToolName: "Bash", ToolCallID: "a", SessionID: "s", ToolStatus: "pending", ToolSuccess: &yes, ToolExitCode: &zero, ToolObservedAt: at}
	steps := appendRichToolUse(nil, use, 100, nil)
	use.Type = EventToolResult
	use.ToolStatus = "in_progress"
	use.ToolObservedAt = at.Add(time.Second)
	steps = mergeRichToolResult(steps, use, "partial", 100)
	step := steps[0]
	if step.Done || step.Success != nil || step.ExitCode != nil || !step.FinishedAt.IsZero() || !step.StartedAt.Equal(at.Add(time.Second)) {
		t.Fatalf("provisional event confirmed outcome: %+v", step)
	}
	use.ToolStatus = "completed"
	use.ToolObservedAt = at.Add(2 * time.Second)
	steps = mergeRichToolResult(steps, use, "final", 100)
	if !steps[0].Done || steps[0].Success == nil || !*steps[0].Success || steps[0].FinishedAt.Sub(steps[0].StartedAt) != time.Second {
		t.Fatalf("explicit result not recorded: %+v", steps[0])
	}
}

func TestRichToolTimingBundledNativePair(t *testing.T) {
	at := time.Now()
	event := Event{Type: EventToolUse, SessionID: "s", ToolCallID: "a", ToolName: "shell",
		ToolStatus: "completed", ToolObservedAt: at.Add(5 * time.Second),
		ToolStartedAt: at.Add(time.Second), ToolFinishedAt: at.Add(2 * time.Second)}
	steps := appendRichToolUse(nil, event, 100, nil)
	if !steps[0].StartedAt.Equal(event.ToolStartedAt) || !steps[0].FinishedAt.Equal(event.ToolFinishedAt) || !steps[0].Done {
		t.Fatalf("native times not retained: %+v", steps[0])
	}
	event.ToolFinishedAt = at
	steps = appendRichToolUse(nil, event, 100, nil)
	if !steps[0].StartedAt.IsZero() || !steps[0].FinishedAt.Equal(event.ToolObservedAt) {
		t.Fatalf("invalid native pair not ignored: %+v", steps[0])
	}
}
