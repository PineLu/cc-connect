package core

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type templateTestPlatform struct{ *stubRichCountsPlatform }

func (p *templateTestPlatform) CardTemplatesEnabled() bool { return true }
func (p *templateTestPlatform) WithCardTemplateData(replyCtx any, data CardTemplateData) any {
	return replyCtx
}
func (p *templateTestPlatform) BuildRichCardWithTemplateData(status CardStatus, title string, steps []ToolStep, body string, streaming bool, footer string, countsOnly bool, data CardTemplateData) string {
	return fmt.Sprintf("status=%s agent=%s model=%s effort=%s ctx=%s elapsed=%s tools=%d thinking=%d counts=%t body=%s", status, data.Agent, data.Model, data.Effort, data.Ctx, data.Elapsed, data.ToolCalls, data.ThinkingEvents, countsOnly, body)
}

func TestCardTemplateEngineTurnSnapshot(t *testing.T) {
	for _, mode := range []string{"full", "counts_only"} {
		t.Run(mode, func(t *testing.T) {
			p := &templateTestPlatform{&stubRichCountsPlatform{&stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}}
			e := NewEngine("template-test", &stubAgent{}, []Platform{p}, "", LangEnglish)
			e.SetDisplayConfig(DisplayCfg{CardMode: "rich", RichActivityMode: mode, ThinkingMessages: true, ToolMessages: true})
			e.SetReplyFooterEnabled(false) // Template data must not depend on rendering a footer.
			key := "feishu:template"
			session := e.sessions.GetOrCreateActive(key)
			as := newControllableSession("card-template")
			as.model = "session-model"
			as.reasoningEffort = "high"
			as.contextUsage = &ContextUsage{UsedTokens: 250, ContextWindow: 1000}
			state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
			e.interactiveStates[key] = state
			done := make(chan struct{})
			go func() {
				e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now().Add(-12*time.Second), nil, nil, state.replyCtx, 0)
				close(done)
			}()
			as.events <- Event{Type: EventThinking, Content: "plan"}
			as.events <- Event{Type: EventToolUse, ToolName: "Bash", ToolInput: "echo"}
			as.events <- Event{Type: EventText, Content: "answer"}
			as.events <- Event{Type: EventResult, Content: "answer", Done: true}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("turn did not finish")
			}
			_, _, updates, _ := p.snapshot()
			if len(updates) == 0 {
				t.Fatal("no final card update")
			}
			final := updates[len(updates)-1]
			for _, want := range []string{"status=done", "agent=Stub", "model=session-model", "effort=high", "ctx=25", "elapsed=⏱ Elapsed 12.0s", "tools=1", "thinking=1", "body=answer"} {
				if !strings.Contains(final, want) {
					t.Errorf("missing %q in %q", want, final)
				}
			}
		})
	}
}
