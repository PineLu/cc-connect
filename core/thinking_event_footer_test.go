package core

import (
	"strings"
	"testing"
	"time"
)

type thinkingFooterRichPlatform struct{ *stubRichCardSilentPlatform }

func (p *thinkingFooterRichPlatform) BuildRichCard(status CardStatus, _ string, steps []ToolStep, markdown string, _ bool, footer string) string {
	return "rich:" + string(status) + " body=" + markdown + " footer=" + footer
}

func TestThinkingEventFooterIndependentOfDisplay(t *testing.T) {
	for _, mode := range []string{"legacy", "full", "counts_only"} {
		t.Run(mode, func(t *testing.T) {
			base := &stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}
			var p Platform = &thinkingFooterRichPlatform{base}
			if mode == "counts_only" {
				p = &stubRichCountsPlatform{base}
			}
			e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
			cfg := DisplayCfg{Mode: "full", CardMode: "rich", ThinkingMessages: false, ToolMessages: true}
			if mode == "legacy" {
				cfg.CardMode = "legacy"
			} else if mode == "counts_only" {
				cfg.RichActivityMode = "counts_only"
			}
			e.SetDisplayConfig(cfg)
			e.SetReplyFooterEnabled(true)
			e.SetShowContextIndicator(true)
			e.SetFooterTemplate("{{.ThinkingEventsText}}")
			key := "feishu:thinking-footer-" + mode
			session := e.sessions.GetOrCreateActive(key)
			as := newControllableSession("thinking-footer-" + mode)
			state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
			e.interactiveStates[key] = state
			for _, ev := range []Event{
				{Type: EventThinking, Content: "  "},
				{Type: EventThinking, Content: "..."},
				{Type: EventThinking, Content: "first chunk"},
				{Type: EventThinking, Content: "second chunk"},
				{Type: EventText, Content: "answer"},
				{Type: EventResult, Content: "answer", Done: true},
			} {
				as.events <- ev
			}
			e.processInteractiveEvents(state, session, e.sessions, key, "m", time.Now(), nil, nil, state.replyCtx, 0)
			_, _, updates, _ := base.snapshot()
			rendered := strings.Join(append(base.getSent(), updates...), "\n")
			if !strings.Contains(rendered, "thinking events 2") {
				t.Fatalf("mode %s: thinking count missing from final footer: %s", mode, rendered)
			}
		})
	}
}

func TestThinkingFooterTemplateZeroAndLocalized(t *testing.T) {
	for _, tt := range []struct {
		lang Language
		want string
	}{
		{LangEnglish, "thinking events 3"},
		{LangChinese, "思考事件 3"},
		{LangJapanese, "思考イベント 3"},
	} {
		e := NewEngine("test", &stubAgent{}, nil, "", tt.lang)
		if got := e.footerThinkingEventsSegment(3); got != tt.want {
			t.Errorf("lang %s: got %q, want %q", tt.lang, got, tt.want)
		}
		if got := e.footerThinkingEventsSegment(0); got != "" {
			t.Errorf("lang %s: zero count should be hidden: %q", tt.lang, got)
		}
	}
}
