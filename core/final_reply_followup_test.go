package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type testFinalFollowupPlatform struct {
	stubPlatformEngine
	events chan string
	fail   bool
}

func (p *testFinalFollowupPlatform) Send(_ context.Context, _ any, s string) error {
	if p.fail {
		return errors.New("mock delivery failure")
	}
	p.events <- "send:" + s
	return nil
}
func (p *testFinalFollowupPlatform) PrepareFinalReplyFollowup(_ any, s string, _ time.Time) (string, func(context.Context)) {
	if !strings.HasSuffix(s, "\nCANDIDATE") {
		return s, nil
	}
	return strings.TrimSuffix(s, "\nCANDIDATE"), func(context.Context) { p.events <- "followup" }
}

func TestFinalReplyFollowupAfterDeliveryOnly(t *testing.T) {
	for _, tc := range []struct {
		name, body     string
		fail, followup bool
	}{
		{"successful", "delivered\nCANDIDATE", false, true},
		{"noCandidate", "delivered", false, false},
		{"deliveryFailed", "delivered\nCANDIDATE", true, false},
		{"silent", "NO_REPLY\nCANDIDATE", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &testFinalFollowupPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}, events: make(chan string, 10), fail: tc.fail}
			e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
			e.SetDisplayConfig(DisplayCfg{Mode: "quiet", CardMode: "legacy"})
			key := "feishu:chat:owner"
			session := e.sessions.GetOrCreateActive(key)
			as := newControllableSession("followup")
			state := &interactiveState{agentSession: as, platform: p, replyCtx: "same-context"}
			e.interactiveStates[key] = state
			as.events <- Event{Type: EventResult, Content: tc.body, Done: true}
			e.processInteractiveEvents(state, session, e.sessions, key, "trigger", time.Now(), nil, nil, state.replyCtx, 0)
			if !tc.fail && tc.name != "silent" {
				select {
				case first := <-p.events:
					if !strings.HasPrefix(first, "send:delivered") || strings.Contains(first, "CANDIDATE") {
						t.Fatalf("first=%q", first)
					}
				case <-time.After(time.Second):
					t.Fatal("no main delivery")
				}
			}
			select {
			case next := <-p.events:
				if !tc.followup || next != "followup" {
					t.Fatalf("unexpected %q", next)
				}
			case <-time.After(80 * time.Millisecond):
				if tc.followup {
					t.Fatal("no followup")
				}
			}
		})
	}
}

type inlineTestPlatform struct {
	stubCompactProgressPlatform
	attached chan string
}

func (p *inlineTestPlatform) SendCandidateAnchor(_ context.Context, _ any, _ string) (any, bool, error) {
	return "om_inline", true, nil
}
func (p *inlineTestPlatform) AttachInlineKnowledgeApproval(_ context.Context, _ any, handle any, final string, ids []string, _ time.Time) {
	if handle == nil || !strings.Contains(final, "完成正文") {
		p.attached <- "invalid:" + strings.Join(ids, ",")
		return
	}
	p.attached <- strings.Join(ids, ",")
}
func TestInlineKnowledgeApprovalUsesReceiptNotModelText(t *testing.T) {
	for _, tc := range []struct {
		name     string
		receipts []string
		want     string
	}{
		{"one", []string{"candidate-a"}, "candidate-a"},
		{"none", nil, ""},
		{"multiple", []string{"candidate-a", "candidate-b", "candidate-a"}, "candidate-a,candidate-b"},
		{"over-limit", []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &inlineTestPlatform{stubCompactProgressPlatform: stubCompactProgressPlatform{stubPlatformEngine: stubPlatformEngine{n: "feishu"}}, attached: make(chan string, 1)}
			e := NewEngine("test", &stubAgent{}, []Platform{p}, "", LangEnglish)
			e.SetDisplayConfig(DisplayCfg{Mode: "full", CardMode: "rich", ToolMessages: false})
			key := "feishu:chat:owner"
			session := e.sessions.GetOrCreateActive(key)
			as := newControllableSession("inline")
			as.events = make(chan Event, len(tc.receipts)+1)
			state := &interactiveState{agentSession: as, platform: p, replyCtx: "ctx"}
			e.interactiveStates[key] = state
			for _, id := range tc.receipts {
				as.events <- Event{Type: EventToolResult, KnowledgeCandidateReceipts: []string{id}}
			}
			as.events <- Event{Type: EventResult, Content: "完成正文", Done: true}
			e.processInteractiveEvents(state, session, e.sessions, key, "msg", time.Now(), nil, nil, state.replyCtx, 0)
			select {
			case got := <-p.attached:
				if got != tc.want {
					t.Fatalf("attached %q, want %q", got, tc.want)
				}
			case <-time.After(100 * time.Millisecond):
				if tc.want != "" {
					t.Fatal("single receipt was not attached")
				}
			}
		})
	}
}
