package core

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type blockedCountsPlatform struct {
	*stubRichCountsPlatform
	started chan struct{}
	once    sync.Once
}

func (p *blockedCountsPlatform) UpdateMessage(ctx context.Context, handle any, content string) error {
	if strings.HasPrefix(content, "counts:status=") {
		p.once.Do(func() { close(p.started) })
		// Simulate a Feishu API request blocked on the network. Canceling the
		// per-turn worker must release it before the terminal card update.
		<-ctx.Done()
		return ctx.Err()
	}
	return p.stubRichCountsPlatform.UpdateMessage(ctx, handle, content)
}

func TestRichCountsSlowIntermediatePatchNeverBlocksTerminal(t *testing.T) {
	base := &stubRichCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}
	p := &blockedCountsPlatform{stubRichCountsPlatform: base, started: make(chan struct{})}
	e := NewEngine("rich-counts-slow", &stubAgent{}, []Platform{p}, "", LangEnglish)
	e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: "counts_only", ThinkingMessages: true, ToolMessages: true})
	e.SetReplyFooterEnabled(true)
	e.SetFooterTemplate("{{.ThinkingEventsText}} · {{.ToolCallsText}}")
	key := "feishu:slow-rich-counts"
	session := e.sessions.GetOrCreateActive(key)
	as := newControllableSession("slow-rich-counts")
	state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
	e.interactiveStates[key] = state

	finished := make(chan struct{})
	go func() {
		e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, nil, state.replyCtx, 0)
		close(finished)
	}()
	as.events <- Event{Type: EventThinking, Content: "PRIVATE_REASON_0"}
	select {
	case <-p.started:
	case <-time.After(4 * time.Second):
		t.Fatal("coalesced periodic network update never started")
	}

	// With the periodic patch deliberately blocked, many incoming ACP events
	// and the terminal result must still be consumed without network delay.
	go func() {
		for i := 0; i < 1000; i++ {
			as.events <- Event{Type: EventThinking, Content: "PRIVATE_REASON"}
		}
		for i := 0; i < 60; i++ {
			as.events <- Event{Type: EventToolUse, ToolName: "Bash", ToolInput: "PRIVATE_COMMAND"}
		}
		as.events <- Event{Type: EventText, Content: "intermediate"}
		as.events <- Event{Type: EventResult, Content: "FINAL_ANSWER", Done: true}
	}()
	select {
	case <-finished:
	case <-time.After(8 * time.Second):
		t.Fatal("terminal result blocked by slow intermediate Feishu patch")
	}

	starts, _, updates, _ := base.snapshot()
	if len(starts) != 1 || len(updates) != 1 {
		t.Fatalf("expected original preview plus only one terminal update, got starts=%d updates=%d", len(starts), len(updates))
	}
	last := updates[0]
	if !strings.Contains(last, "final:status=done") || !strings.Contains(last, "FINAL_ANSWER") {
		t.Fatalf("terminal card lost or overwritten: %s", last)
	}
	if !strings.Contains(last, "thinking events 1001") || !strings.Contains(last, "tools 60") {
		t.Fatalf("final counters were not captured from all events: %s", last)
	}
	for _, secret := range []string{"PRIVATE_REASON", "PRIVATE_COMMAND"} {
		if strings.Contains(strings.Join(starts, ""), secret) || strings.Contains(last, secret) {
			t.Fatalf("activity details leaked in counts-only card: %s", secret)
		}
	}
}

type countsUpdateRecorder struct {
	mu       sync.Mutex
	contents []string
}

func (r *countsUpdateRecorder) UpdateMessage(_ context.Context, _ any, card string) error {
	r.mu.Lock()
	r.contents = append(r.contents, card)
	r.mu.Unlock()
	return nil
}

func TestRichCountsUpdatesCoalesceToLatestFrame(t *testing.T) {
	recorder := &countsUpdateRecorder{}
	writer := newRichCountsUpdater(context.Background(), recorder, nil, "test")
	for i := 0; i < 1200; i++ {
		writer.Queue(richCountsFrame{handle: "card-a", card: fmt.Sprintf("count=%d", i)})
	}
	deadline := time.After(4 * time.Second)
	for {
		recorder.mu.Lock()
		got := append([]string(nil), recorder.contents...)
		recorder.mu.Unlock()
		if len(got) > 0 {
			writer.Close()
			if len(got) != 1 || got[0] != "count=1199" {
				t.Fatalf("coalescing writes = %q, want a single latest frame", got)
			}
			return
		}
		select {
		case <-deadline:
			writer.Close()
			t.Fatal("coalesced status update was not delivered")
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}
