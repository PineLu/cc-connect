package core

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

type replyProcessTestPlatform struct {
	*stubRichCardSilentPlatform
	process, final string
	useSplit       bool
	segments       int
}

func (p *replyProcessTestPlatform) FoldRichReplyProcess(card string, process []string, final string) string {
	p.process, p.final = strings.Join(process, ""), final
	p.useSplit, p.segments = true, len(process)
	return card + " folded"
}

func TestRichReplyProcessFoldsOnlyCompletedTextWithToolBoundary(t *testing.T) {
	for _, tc := range []struct {
		name      string
		enabled   bool
		toolCount int
		lastText  string
		result    string
		want      bool
	}{
		{"watcher style 13 notes", true, 13, "最终结论", "", true},
		{"watcher trailing blank lines", true, 3, "最终结论\n\n", "", true},
		{"default off", false, 1, "最终结论", "", false},
		{"no tool", true, 0, "直接回答", "", false},
		{"no conclusion after tool", true, 1, "", "", false},
		{"provider result disagrees", true, 1, "已流式回答", "不一样的最终正文", false},
		{"provider result is final suffix", true, 1, "最终结论", "最终结论", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &replyProcessTestPlatform{stubRichCardSilentPlatform: &stubRichCardSilentPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}}
			e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
			e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: true, FoldReplyProcess: tc.enabled})
			key := "feishu:reply-process"
			session := e.sessions.GetOrCreateActive(key)
			ag := newControllableSession("s-reply-process")
			state := &interactiveState{agentSession: ag, platform: p, replyCtx: "reply"}
			e.interactiveStates[key] = state
			var notes strings.Builder
			events := make([]Event, 0, tc.toolCount*3+2)
			for i := 0; i < tc.toolCount; i++ {
				msg := fmt.Sprintf("第 %d 段查证进度。\n", i+1)
				notes.WriteString(msg)
				id := fmt.Sprint(i)
				events = append(events,
					Event{Type: EventText, Content: "第 "},
					Event{Type: EventText, Content: strings.TrimPrefix(msg, "第 ")},
					Event{Type: EventToolUse, ToolCallID: id, ToolName: "Bash"},
					Event{Type: EventToolResult, ToolCallID: id, ToolResult: "ok"},
					Event{Type: EventToolUse, ToolCallID: id + "-next", ToolName: "Bash"},
					Event{Type: EventToolResult, ToolCallID: id + "-next", ToolResult: "ok"},
				)
			}
			if tc.lastText != "" {
				events = append(events, Event{Type: EventText, Content: tc.lastText})
			}
			events = append(events, Event{Type: EventResult, Content: tc.result, Done: true})
			go func() {
				for _, event := range events {
					ag.events <- event
				}
			}()
			e.processInteractiveEvents(state, session, e.sessions, key, "m1", time.Now(), nil, nil, state.replyCtx, 0)
			if p.useSplit != tc.want {
				t.Fatalf("fold=%v, want %v", p.useSplit, tc.want)
			}
			if tc.want {
				if p.segments != tc.toolCount {
					t.Fatalf("counted %d process segments; want %d", p.segments, tc.toolCount)
				}
				if p.process != notes.String() || p.final != strings.TrimRight(tc.lastText, "\n ") {
					t.Fatalf("wrong boundary: process %q, final %q", p.process, p.final)
				}
				h := session.GetHistory(0)
				if len(h) == 0 || h[len(h)-1].Content != notes.String()+strings.TrimRight(tc.lastText, "\n ") {
					t.Fatal("history changed")
				}
			}
		})
	}
}

func TestRichReplyProcessKeepsWhitespaceAndResetsAfterInterruption(t *testing.T) {
	var r richReplyProcess
	r.appendText("first")
	r.appendText(" part")
	r.beforeTool()
	r.appendText("\n\n")
	r.beforeTool()
	r.appendText("second")
	r.beforeTool()
	r.appendText("final\n ")
	process, final, reason := r.finish("first part\n\nsecondfinal")
	if reason != "" || len(process) != 2 || process[0] != "first part\n\n" || process[1] != "second" || final != "final" {
		t.Fatalf("unexpected segments: %q + %q (%s)", process, final, reason)
	}
	r.block("permission")
	r.appendText("ignored")
	if p, _, reason := r.finish("ignored"); p != nil || reason != "permission" {
		t.Fatalf("interrupted turn folded: %q (%s)", p, reason)
	}
	r = richReplyProcess{}
	r.appendText("next progress")
	r.beforeTool()
	r.appendText("next final")
	if p, f, reason := r.finish("next progressnext final"); len(p) != 1 || f != "next final" || reason != "" {
		t.Fatalf("next turn inherited state: %q + %q (%s)", p, f, reason)
	}
}
