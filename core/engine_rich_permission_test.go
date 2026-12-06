package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type trackedRichPermissionPlatform struct {
	stubRichCardSilentPlatform
	trackerMu    sync.Mutex
	updateHandle []any
	streamHandle []any
	failUpdateAt int
}

func (p *trackedRichPermissionPlatform) UpdateMessage(ctx context.Context, handle any, content string) error {
	p.trackerMu.Lock()
	p.updateHandle = append(p.updateHandle, handle)
	call := len(p.updateHandle)
	fail := p.failUpdateAt == call
	p.trackerMu.Unlock()
	if fail {
		return errors.New("simulated rich-card update failure")
	}
	return p.stubRichCardSilentPlatform.UpdateMessage(ctx, handle, content)
}

func (p *trackedRichPermissionPlatform) StreamRichCardText(ctx context.Context, handle any, content string) error {
	p.trackerMu.Lock()
	p.streamHandle = append(p.streamHandle, handle)
	p.trackerMu.Unlock()
	return p.stubRichCardSilentPlatform.StreamRichCardText(ctx, handle, content)
}

type permissionReplyProcessPlatform struct {
	trackedRichPermissionPlatform
	folded bool
}

func (p *permissionReplyProcessPlatform) FoldRichReplyProcess(card string, _ []string, _ string) string {
	p.folded = true
	return card
}

func TestRichCardPermissionContinuationReusesSameCard(t *testing.T) {
	p := &permissionReplyProcessPlatform{trackedRichPermissionPlatform: trackedRichPermissionPlatform{
		stubRichCardSilentPlatform: stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}},
	}}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: true, FoldReplyProcess: true})
	key := "feishu:rich-permission-continuation"
	session := e.sessions.GetOrCreateActive(key)
	agentSession := newControllableSession("s-rich-permission-continuation")
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state

	agentSession.events <- Event{Type: EventText, Content: "before permission"}
	agentSession.events <- Event{Type: EventToolUse, ToolName: "Bash", ToolInput: "echo before"}
	agentSession.events <- Event{Type: EventToolResult, ToolName: "Bash", ToolResult: "before ok"}
	agentSession.events <- Event{Type: EventPermissionRequest, RequestID: "r1", ToolName: "Bash", ToolInput: "echo permission"}
	agentSession.events <- Event{Type: EventToolUse, ToolName: "Bash", ToolInput: "echo after"}
	agentSession.events <- Event{Type: EventToolResult, ToolName: "Bash", ToolResult: "after ok"}
	agentSession.events <- Event{Type: EventText, Content: "after permission"}
	agentSession.events <- Event{Type: EventResult, Content: "after permission", Done: true}

	done := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "m1", time.Now(), nil, nil, state.replyCtx, 0)
		close(done)
	}()

	deadline := time.After(5 * time.Second)
	for {
		state.mu.Lock()
		pending := state.pending
		state.mu.Unlock()
		if pending != nil {
			close(pending.Resolved)
			break
		}
		select {
		case <-deadline:
			t.Fatal("permission request was not reached")
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish after permission resolution")
	}

	starts, _, updates, _ := p.snapshot()
	if len(starts) != 1 {
		t.Fatalf("rich card starts = %v; want exactly one card reused across permission", starts)
	}
	waitingFound, resumedFound := false, false
	for _, update := range updates {
		waitingFound = waitingFound || strings.Contains(update, "status=waiting_permission")
		resumedFound = resumedFound || strings.Contains(update, "status=working")
	}
	if !waitingFound || !resumedFound {
		t.Fatalf("card did not transition through waiting and working states: %v", updates)
	}
	if len(updates) == 0 || !strings.Contains(updates[len(updates)-1], "status=done steps=2") ||
		!strings.Contains(updates[len(updates)-1], "before permission") || !strings.Contains(updates[len(updates)-1], "after permission") {
		t.Fatalf("final card did not retain both segments and both tool steps: %v", updates)
	}
	if p.folded {
		t.Fatal("turn with user permission must keep the existing body layout")
	}
	p.trackerMu.Lock()
	updateHandles := append([]any(nil), p.updateHandle...)
	streamHandles := append([]any(nil), p.streamHandle...)
	p.trackerMu.Unlock()
	for _, handle := range updateHandles {
		if handle != "handle-1" {
			t.Fatalf("card update switched handles: %v", updateHandles)
		}
	}
	for _, handle := range streamHandles {
		if handle != "handle-1" {
			t.Fatalf("card text stream switched handles: %v", streamHandles)
		}
	}
	if len(updateHandles) < 3 {
		t.Fatalf("expected waiting, resume and final updates, got handles %v", updateHandles)
	}
}

func TestRichCardPermissionUpdateFailureFallsBackToNewCard(t *testing.T) {
	p := &trackedRichPermissionPlatform{
		stubRichCardSilentPlatform: stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}},
		failUpdateAt:               1,
	}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: true})
	key := "feishu:rich-permission-update-failure"
	session := e.sessions.GetOrCreateActive(key)
	agentSession := newControllableSession("s-rich-permission-update-failure")
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state

	agentSession.events <- Event{Type: EventText, Content: "before permission"}
	agentSession.events <- Event{Type: EventPermissionRequest, RequestID: "r1", ToolName: "Bash", ToolInput: "echo permission"}
	agentSession.events <- Event{Type: EventText, Content: "after permission"}
	agentSession.events <- Event{Type: EventResult, Content: "after permission", Done: true}

	done := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "m1", time.Now(), nil, nil, state.replyCtx, 0)
		close(done)
	}()

	deadline := time.After(5 * time.Second)
	for {
		state.mu.Lock()
		pending := state.pending
		state.mu.Unlock()
		if pending != nil {
			close(pending.Resolved)
			break
		}
		select {
		case <-deadline:
			t.Fatal("permission request was not reached")
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish after permission resolution")
	}

	starts, _, updates, _ := p.snapshot()
	if len(starts) != 2 {
		t.Fatalf("rich card starts = %v; want safe split-card fallback", starts)
	}
	if strings.Contains(starts[1], "before permission") || !strings.Contains(starts[1], "after permission") {
		t.Fatalf("fallback continuation card contains wrong segment: %q", starts[1])
	}
	if len(updates) < 2 || !strings.Contains(updates[len(updates)-1], "status=done") ||
		!strings.Contains(updates[len(updates)-1], "after permission") || strings.Contains(updates[len(updates)-1], "before permission") {
		t.Fatalf("fallback card did not finalize correctly: %v", updates)
	}
	p.trackerMu.Lock()
	handles := append([]any(nil), p.updateHandle...)
	p.trackerMu.Unlock()
	if len(handles) < 3 || handles[0] != "handle-1" || handles[len(handles)-1] != "handle-2" {
		t.Fatalf("fallback update handles = %v; want old card then new card", handles)
	}
}

func TestRichCardPermissionStopFinalizesWaitingCard(t *testing.T) {
	p := &trackedRichPermissionPlatform{
		stubRichCardSilentPlatform: stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}},
	}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: true})
	key := "feishu:rich-permission-stop"
	session := e.sessions.GetOrCreateActive(key)
	agentSession := newControllableSession("s-rich-permission-stop")
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state

	agentSession.events <- Event{Type: EventText, Content: "before permission"}
	agentSession.events <- Event{Type: EventPermissionRequest, RequestID: "r1", ToolName: "Bash", ToolInput: "echo permission"}
	agentSession.events <- Event{Type: EventText, Content: "after permission"}
	agentSession.events <- Event{Type: EventResult, Content: "after permission", Done: true}

	done := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "m1", time.Now(), nil, nil, state.replyCtx, 0)
		close(done)
	}()

	deadline := time.After(5 * time.Second)
	for {
		state.mu.Lock()
		pending := state.pending
		state.mu.Unlock()
		if pending != nil {
			state.markStopped()
			pending.resolve()
			break
		}
		select {
		case <-deadline:
			t.Fatal("permission request was not reached")
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stopped turn did not exit")
	}

	starts, _, updates, _ := p.snapshot()
	if len(starts) != 1 || len(updates) < 2 || !strings.Contains(updates[len(updates)-1], "status=stopped") {
		t.Fatalf("stopped permission card operations: starts=%v updates=%v", starts, updates)
	}
}

func TestRichCardPermissionAtTurnEndDoesNotSendEmptyCard(t *testing.T) {
	p := &trackedRichPermissionPlatform{
		stubRichCardSilentPlatform: stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}},
	}
	e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: true})
	key := "feishu:rich-permission-at-end"
	session := e.sessions.GetOrCreateActive(key)
	agentSession := newControllableSession("s-rich-permission-at-end")
	state := &interactiveState{agentSession: agentSession, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state
	agentSession.events <- Event{Type: EventText, Content: "before permission"}
	agentSession.events <- Event{Type: EventPermissionRequest, RequestID: "r1", ToolName: "Bash", ToolInput: "echo ok"}
	agentSession.events <- Event{Type: EventResult, Content: "before permission", Done: true}

	done := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "m1", time.Now(), nil, nil, state.replyCtx, 0)
		close(done)
	}()
	deadline := time.After(5 * time.Second)
	for {
		state.mu.Lock()
		pending := state.pending
		state.mu.Unlock()
		if pending != nil {
			close(pending.Resolved)
			break
		}
		select {
		case <-deadline:
			t.Fatal("permission request was not reached")
		case <-time.After(5 * time.Millisecond):
		}
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish")
	}
	starts, _, updates, _ := p.snapshot()
	if len(starts) != 1 || len(updates) < 3 || !strings.Contains(updates[len(updates)-1], "status=done") ||
		!strings.Contains(updates[len(updates)-1], "before permission") {
		t.Fatalf("card operations: starts=%v updates=%v; want one finalized card with waiting/resume transitions", starts, updates)
	}
	if sent := p.getSent(); len(sent) != 1 {
		t.Fatalf("sent messages = %v; want only permission prompt and no empty completion card", sent)
	}
}
