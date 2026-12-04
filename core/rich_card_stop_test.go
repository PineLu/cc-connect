package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type stoppedCountsPlatform struct{ *stubRichCardSilentPlatform }

func (p *stoppedCountsPlatform) BuildRichCard(status CardStatus, title string, steps []ToolStep, markdown string, streaming bool, footer string) string {
	return fmt.Sprintf("full:status=%s title=%q steps=%+v body=%q footer=%q streaming=%t",
		status, title, steps, markdown, footer, streaming)
}

func (p *stoppedCountsPlatform) BuildRichCardCounts(status CardStatus, title string, thinkingEvents, toolCalls int, markdown string, streaming bool, footer string) string {
	return fmt.Sprintf("status=%s title=%q thinking=%d tools=%d body=%q footer=%q streaming=%t",
		status, title, thinkingEvents, toolCalls, markdown, footer, streaming)
}

func TestStopRichCountsOnlyFinalizesExistingCard(t *testing.T) {
	p := &stoppedCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}
	e := NewEngine("stop-test", &stubAgent{}, []Platform{p}, "", LangChinese)
	e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "counts_only", ThinkingMessages: true, ToolMessages: true})
	e.SetReplyFooterEnabled(true)
	e.SetShowContextIndicator(true)
	e.SetFooterTemplate("{{.ThinkingEventsText}} · {{.ThinkingCountText}} · {{.ToolCallsText}} · {{.Elapsed}}")
	key := "feishu:stop-rich-counts"
	session := e.sessions.GetOrCreateActive(key)
	as := newControllableSession("stop-rich-counts")
	state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state
	finished := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, nil, state.replyCtx, 0)
		close(finished)
	}()

	for _, ev := range []Event{
		{Type: EventThinking, Content: "PRIVATE_REASON_1"},
		{Type: EventThinking, Content: "PRIVATE_REASON_2"},
		{Type: EventToolUse, ToolName: "Bash", ToolInput: "PRIVATE_COMMAND"},
		{Type: EventText, Content: "已产生的部分结果"},
	} {
		as.events <- ev
	}
	deadline := time.After(3 * time.Second)
	for {
		starts, streams, updates, _ := p.snapshot()
		if len(starts) > 0 &&
			strings.Contains(strings.Join(updates, "\n"), "tools=1") &&
			(strings.Contains(strings.Join(streams, "\n"), "已产生的部分结果") ||
				strings.Contains(strings.Join(updates, "\n"), "已产生的部分结果")) {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the running card never showed events and partial output")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	e.cmdStop(p, &Message{SessionKey: key, ReplyCtx: "ctx"})
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("/stop did not let the event loop exit")
	}
	starts, streams, updates, _ := p.snapshot()
	if len(starts) != 1 || len(updates) == 0 {
		t.Fatalf("expected exactly one existing card and updates: starts=%d, updates=%d", len(starts), len(updates))
	}
	final := updates[len(updates)-1]
	for _, expected := range []string{
		"status=stopped", `title="已手动终止"`, "thinking=2", "tools=1",
		"已产生的部分结果", "思考事件 2", "思考 1 次", "工具 1", "streaming=false",
	} {
		if !strings.Contains(final, expected) {
			t.Errorf("stopped card missing %q: %s", expected, final)
		}
	}
	if strings.Contains(final, "PRIVATE_REASON") || strings.Contains(final, "PRIVATE_COMMAND") {
		t.Fatalf("stopped card leaked private activity: %s", final)
	}
	if len(streams) == 0 {
		t.Error("partial text was never streamed")
	}
	if got := p.getSent(); len(got) != 1 || !strings.Contains(got[0], "停止") {
		t.Fatalf("stop should only send its existing command confirmation: %q", got)
	}
}

func TestStopRichFullFinalizesExistingCard(t *testing.T) {
	p := &stoppedCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}
	e := NewEngine("stop-test", &stubAgent{}, []Platform{p}, "", LangChinese)
	e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "full", ThinkingMessages: true, ToolMessages: true})
	e.SetReplyFooterEnabled(true)
	e.SetShowContextIndicator(true)
	e.SetFooterTemplate("{{.ThinkingEventsText}} · {{.ThinkingCountText}} · {{.ToolCallsText}} · {{.Elapsed}}")
	key := "feishu:stop-rich-full"
	session := e.sessions.GetOrCreateActive(key)
	as := newControllableSession("stop-rich-full")
	state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state
	finished := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, nil, state.replyCtx, 0)
		close(finished)
	}()

	for _, ev := range []Event{
		{Type: EventThinking, Content: "visible reasoning"},
		{Type: EventToolUse, ToolName: "Bash", ToolInput: "echo visible-command"},
		{Type: EventToolResult, ToolName: "Bash", ToolResult: "visible-result"},
		{Type: EventText, Content: "已产生的部分结果"},
	} {
		as.events <- ev
	}
	deadline := time.After(3 * time.Second)
	for {
		starts, streams, updates, _ := p.snapshot()
		if len(starts) > 0 &&
			strings.Contains(strings.Join(updates, "\n"), "Name:Bash") &&
			(strings.Contains(strings.Join(streams, "\n"), "已产生的部分结果") ||
				strings.Contains(strings.Join(updates, "\n"), "已产生的部分结果")) {
			break
		}
		select {
		case <-deadline:
			t.Fatal("the full rich card never showed tool details and partial output")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	e.cmdStop(p, &Message{SessionKey: key, ReplyCtx: "ctx"})
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("/stop did not let the full rich-card event loop exit")
	}

	starts, streams, updates, _ := p.snapshot()
	if len(starts) != 1 || len(updates) == 0 {
		t.Fatalf("expected one existing full card and updates: starts=%d, updates=%d", len(starts), len(updates))
	}
	final := updates[len(updates)-1]
	for _, expected := range []string{
		"full:status=stopped", `title="已手动终止"`, "Name:Thinking", "Name:Bash",
		"visible-command", "visible-result", "已产生的部分结果", "思考事件 1", "思考 1 次", "工具 1", "streaming=false",
	} {
		if !strings.Contains(final, expected) {
			t.Errorf("stopped full card missing %q: %s", expected, final)
		}
	}
	if len(streams) == 0 {
		t.Error("partial text was never streamed")
	}
	if got := p.getSent(); len(got) != 1 || !strings.Contains(got[0], "停止") {
		t.Fatalf("stop should only send its existing command confirmation: %q", got)
	}
}

func TestStopRichCountsOnlyWithoutCardDoesNotCreateOne(t *testing.T) {
	p := &stoppedCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}
	e := NewEngine("stop-test", &stubAgent{}, []Platform{p}, "", LangChinese)
	e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "counts_only", ThinkingMessages: true, ToolMessages: true})
	key := "feishu:stop-without-card"
	session := e.sessions.GetOrCreateActive(key)
	as := newControllableSession("stop-no-card")
	state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state
	state.markStopped()
	e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, nil, state.replyCtx, 0)
	starts, streams, updates, _ := p.snapshot()
	if len(starts)+len(streams)+len(updates) != 0 {
		t.Fatalf("stopping a turn without a preview must not create or update cards: starts=%d streams=%d updates=%d", len(starts), len(streams), len(updates))
	}
}

type stopHandleTrackingPlatform struct {
	*stoppedCountsPlatform
	mu      sync.Mutex
	updates map[string][]string
}

func (p *stopHandleTrackingPlatform) UpdateMessage(ctx context.Context, handle any, content string) error {
	p.mu.Lock()
	if p.updates == nil {
		p.updates = make(map[string][]string)
	}
	p.updates[fmt.Sprint(handle)] = append(p.updates[fmt.Sprint(handle)], content)
	p.mu.Unlock()
	return p.stoppedCountsPlatform.UpdateMessage(ctx, handle, content)
}

func TestStopRichCountsOnlyDoesNotChangeNextTurnCard(t *testing.T) {
	base := &stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
	p := &stopHandleTrackingPlatform{stoppedCountsPlatform: &stoppedCountsPlatform{base}}
	e := NewEngine("stop-test", &stubAgent{}, []Platform{p}, "", LangChinese)
	e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "counts_only", ThinkingMessages: true, ToolMessages: true})
	key := "feishu:stopped-and-resumed"
	start := func(id string, events []Event) chan struct{} {
		session := e.sessions.GetOrCreateActive(key)
		as := newControllableSession(id)
		state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
		e.interactiveMu.Lock()
		e.interactiveStates[key] = state
		e.interactiveMu.Unlock()
		finished := make(chan struct{})
		go func() {
			e.processInteractiveEvents(state, session, e.sessions, key, id, time.Now(), nil, nil, state.replyCtx, 0)
			close(finished)
		}()
		for _, event := range events {
			as.events <- event
		}
		return finished
	}
	waitForCards := func(want int) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			starts, _, _, _ := base.snapshot()
			if len(starts) >= want {
				return
			}
			select {
			case <-deadline:
				t.Fatalf("wanted %d card(s), got %d", want, len(starts))
			default:
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	oldFinished := start("old", []Event{{Type: EventThinking, Content: "old hidden thought"}})
	waitForCards(1)
	e.cmdStop(p, &Message{SessionKey: key, ReplyCtx: "ctx"})
	newFinished := start("new", []Event{
		{Type: EventThinking, Content: "new hidden thought"},
		{Type: EventText, Content: "新任务的结果"},
		{Type: EventResult, Content: "新任务的结果", Done: true},
	})
	waitForCards(2)
	for _, done := range []chan struct{}{oldFinished, newFinished} {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("stopped or resumed turn did not finish")
		}
	}
	p.mu.Lock()
	oldUpdates := append([]string(nil), p.updates["handle-1"]...)
	newUpdates := append([]string(nil), p.updates["handle-2"]...)
	p.mu.Unlock()
	if !strings.Contains(strings.Join(oldUpdates, "\n"), "status=stopped") {
		t.Fatalf("old card did not become stopped: %q", oldUpdates)
	}
	if !strings.Contains(strings.Join(newUpdates, "\n"), "status=done") || strings.Contains(strings.Join(newUpdates, "\n"), "status=stopped") {
		t.Fatalf("resumed turn's card was incorrectly stopped: %q", newUpdates)
	}
}

func TestStopRichCountsOnlyCloseAndSendRaces(t *testing.T) {
	for _, cause := range []string{"closed events", "send failure"} {
		t.Run(cause, func(t *testing.T) {
			for i := 0; i < 20; i++ {
				base := &stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
				p := &stoppedCountsPlatform{base}
				e := NewEngine("stop-test", &stubAgent{}, []Platform{p}, "", LangChinese)
				e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "counts_only", ThinkingMessages: true, ToolMessages: true})
				key := fmt.Sprintf("feishu:stop-race-%s-%d", cause, i)
				session := e.sessions.GetOrCreateActive(key)
				as := newControllableSession(fmt.Sprintf("race-%d", i))
				state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
				e.interactiveStates[key] = state
				pending := make(chan error, 1)
				finished := make(chan struct{})
				go func() {
					e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, pending, state.replyCtx, 0)
					close(finished)
				}()
				as.events <- Event{Type: EventThinking, Content: "secret thought"}
				deadline := time.After(2 * time.Second)
				for {
					starts, _, _, _ := base.snapshot()
					if len(starts) == 1 {
						break
					}
					select {
					case <-deadline:
						t.Fatal("no card appeared before cancellation")
					default:
						time.Sleep(time.Millisecond)
					}
				}
				state.markStopped()
				if cause == "closed events" {
					close(as.events)
				} else {
					pending <- fmt.Errorf("cancelled send")
				}
				select {
				case <-finished:
				case <-time.After(2 * time.Second):
					t.Fatal("cancellation did not terminate event loop")
				}
				_, _, updates, _ := base.snapshot()
				if len(updates) == 0 || !strings.Contains(updates[len(updates)-1], "status=stopped") {
					t.Fatalf("stop %q did not finalize original card: %v", cause, updates)
				}
				if strings.Contains(strings.Join(base.getSent(), "\n"), "cancelled send") {
					t.Fatal("intentional stop was incorrectly reported as a send error")
				}
			}
		})
	}
}

// Snapshot the actual stop-finalization rows, not just the header.
type stoppedToolSnapshotPlatform struct {
	*stoppedCountsPlatform
	final chan []ToolStep
}

func (p *stoppedToolSnapshotPlatform) BuildRichCard(status CardStatus, title string, steps []ToolStep, markdown string, streaming bool, footer string) string {
	if status == CardStatusStopped && !streaming {
		p.final <- append([]ToolStep(nil), steps...)
	}
	return p.stoppedCountsPlatform.BuildRichCard(status, title, steps, markdown, streaming, footer)
}

func TestStopRichFullParallelToolOutOfOrder(t *testing.T) {
	for _, flavor := range []string{"claude", "hermes-acp"} {
		t.Run(flavor, func(t *testing.T) {
			p := &stoppedToolSnapshotPlatform{stoppedCountsPlatform: &stoppedCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}, final: make(chan []ToolStep, 4)}
			e := NewEngine("stop-test", &stubAgent{}, []Platform{p}, "", LangChinese)
			e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "full", ToolMessages: true, ToolMaxLen: 100})
			key := "feishu:parallel-stop-" + flavor
			session := e.sessions.GetOrCreateActive(key)
			as := newControllableSession("parallel-stop")
			state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
			e.interactiveStates[key] = state
			finished := make(chan struct{})
			go func() {
				e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, nil, state.replyCtx, 0)
				close(finished)
			}()
			no, yes := false, true
			zero := 0
			a := Event{Type: EventToolUse, ToolName: "Bash", ToolCallID: "a", SessionID: "s", ToolInput: "slow-a"}
			b := Event{Type: EventToolUse, ToolName: "Bash", ToolCallID: "b", SessionID: "s", ToolInput: "fast-b"}
			fail := Event{Type: EventToolResult, ToolCallID: "b", SessionID: "s", ToolResult: "FAIL-B"}
			if flavor == "claude" {
				fail.ToolFinished = true
				fail.ToolSuccess = &no
			} else {
				a.ToolStatus = "pending"
				b.ToolStatus = "in_progress"
				fail.ToolStatus = "failed"
			}
			// Second call fails before first finishes; a late nonterminal update
			// carrying provisional success must not mark the first call successful.
			running := Event{Type: EventToolResult, ToolName: "Bash", ToolCallID: "a", SessionID: "s", ToolStatus: "in_progress", ToolSuccess: &yes, ToolExitCode: &zero, ToolResult: "STILL-RUNNING-A"}
			for _, ev := range []Event{a, b, fail, running} {
				as.events <- ev
			}
			deadline := time.After(3 * time.Second)
			for {
				_, _, updates, _ := p.snapshot()
				if strings.Contains(strings.Join(updates, "\n"), "STILL-RUNNING-A") {
					break
				}
				select {
				case <-deadline:
					t.Fatal("parallel events not rendered")
				default:
					time.Sleep(5 * time.Millisecond)
				}
			}
			e.cmdStop(p, &Message{SessionKey: key, ReplyCtx: "ctx"})
			select {
			case <-finished:
			case <-time.After(3 * time.Second):
				t.Fatal("stop did not finish")
			}
			select {
			case rows := <-p.final:
				if len(rows) != 2 || rows[0].ToolCallID != "a" || rows[1].ToolCallID != "b" {
					t.Fatalf("wrong rows: %+v", rows)
				}
				if rows[0].Done || rows[0].Success != nil || rows[0].ExitCode != nil || !rows[0].FinishedAt.IsZero() {
					t.Fatalf("stopped tool has invented outcome: %+v", rows[0])
				}
				if !rows[1].Done || rows[1].Result != "FAIL-B" || rows[1].FinishedAt.IsZero() {
					t.Fatalf("failure lost: %+v", rows[1])
				}
				if flavor == "claude" && (rows[1].Success == nil || *rows[1].Success) {
					t.Fatal("Claude failure lost")
				}
				if flavor == "hermes-acp" && rows[1].Status != "failed" {
					t.Fatal("ACP failure lost")
				}
			default:
				t.Fatal("missing stop snapshot")
			}
		})
	}
}
