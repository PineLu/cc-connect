package feishu

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func installTestAvatar(p *Platform, key string) *botAvatarState {
	state := testAvatarState()
	state.record.Store(&botAvatarRecord{ImageKey: key, BotOpenID: "bot-a"})
	p.avatar.current.Store(state)
	return state
}

func headerDecoration(t *testing.T, raw string) (key, tag, color string) {
	t.Helper()
	h, _ := templateCard(t, raw)["header"].(map[string]any)
	if h == nil {
		return
	}
	if icon, ok := h["icon"].(map[string]any); ok {
		key, _ = icon["img_key"].(string)
		if icon["tag"] != "custom_icon" {
			t.Fatal("wrong avatar icon tag")
		}
	}
	if tags, ok := h["text_tag_list"].([]any); ok && len(tags) > 0 {
		m := tags[0].(map[string]any)
		tag, _ = m["text"].(map[string]any)["content"].(string)
		color, _ = m["color"].(string)
	}
	return
}

func TestCardHeaderAvatarTagStatusColors(t *testing.T) {
	p := &Platform{}
	p.SetCardTemplatesWithHeaderOptions("{{.Summary}}", "{{.StatusText}} · {{.Tools}} 步", 64, core.CardHeaderOptions{Style: "avatar", TagTemplate: "{{if .Elapsed}}⏱ {{.Elapsed}}{{end}}"})
	installTestAvatar(p, "img_avatar")
	data := core.CardTemplateData{Agent: "Hermes", ToolCalls: 3, Elapsed: "39.4 秒", Lang: core.LangChinese}
	for _, tc := range []struct {
		status    core.CardStatus
		color     string
		streaming bool
	}{
		{core.CardStatusThinking, "blue", true}, {core.CardStatusWorking, "blue", true}, {core.CardStatusDone, "green", false}, {core.CardStatusStopped, "grey", false}, {core.CardStatusError, "red", false}, {core.CardStatusWaitingPermission, "yellow", true},
	} {
		for _, counts := range []bool{true, false} {
			raw := p.BuildRichCardWithTemplateData(tc.status, "", nil, "answer", tc.streaming, "footer", counts, data)
			title, color := templateHeader(t, raw)
			if color != tc.color || !strings.HasSuffix(title, " · 3 步") {
				t.Fatalf("status=%s title=%s color=%s", tc.status, title, color)
			}
			if key, tag, col := headerDecoration(t, raw); key != "img_avatar" || tag != "⏱ 39.4 秒" || col != "neutral" {
				t.Fatalf("status=%s key=%s tag=%s color=%s", tc.status, key, tag, col)
			}
			if templateSummary(t, raw) != "answer" || !strings.Contains(raw, richCardMainTextElementID) || !strings.Contains(raw, "footer") {
				t.Fatal("body/summary/footer changed")
			}
		}
	}
	// No SDK client on this platform: rendering 100 cards cannot make a network call.
	for i := 0; i < 100; i++ {
		raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "answer", false, "", true, data)
		if key, _, _ := headerDecoration(t, raw); key != "img_avatar" {
			t.Fatal("avatar lost")
		}
	}
}

func TestCardHeaderTagIndependentAndFailOpen(t *testing.T) {
	p := &Platform{}
	data := core.CardTemplateData{Agent: "Codex", Elapsed: "12s"}
	build := func() string {
		return p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "answer", false, "", true, data)
	}
	p.SetCardTemplatesWithHeaderOptions("", "", 32, core.CardHeaderOptions{Style: "legacy", TagTemplate: "{{.Agent}} {{.Elapsed}}"})
	if _, color := templateHeader(t, build()); color != "green" {
		t.Fatal("legacy completion color changed")
	}
	if key, tag, _ := headerDecoration(t, build()); key != "" || tag != "Codex 12s" {
		t.Fatal("tag not independent")
	}
	for _, bad := range []string{"", "{{", "{{.Missing}}", "{{if .Ctx}}x{{end}}"} {
		p.SetCardTemplatesWithHeaderOptions("", "", 32, core.CardHeaderOptions{Style: "avatar", TagTemplate: bad})
		if key, tag, _ := headerDecoration(t, build()); key != "" || tag != "" {
			t.Fatalf("bad template %q did not fail open", bad)
		}
	}
	p.SetCardTemplatesWithHeaderOptions("", "", 32, core.CardHeaderOptions{TagTemplate: strings.Repeat("字", 30)})
	if _, tag, _ := headerDecoration(t, build()); len([]rune(tag)) != cardTagMaxRunes {
		t.Fatal("tag rune limit")
	}
	p.SetCardTemplates("", "", 32)
	if key, tag, _ := headerDecoration(t, build()); key != "" || tag != "" || p.CardTemplatesEnabled() {
		t.Fatal("default changed")
	}
	if _, ok := templateCard(t, buildCardJSON("answer"))["header"]; ok {
		t.Fatal("legacy card gained header")
	}
}

func TestCardHeaderAvatarAndTagSurviveCardUpdates(t *testing.T) {
	p, stub := newCardkitStubPlatform(t)
	p.SetCardTemplatesWithHeaderOptions("{{.Summary}}", "{{.StatusText}}", 32, core.CardHeaderOptions{Style: "avatar", TagTemplate: "{{.Elapsed}}"})
	installTestAvatar(p, "img_avatar")
	ctx := context.Background()
	for _, status := range []core.CardStatus{core.CardStatusDone, core.CardStatusStopped} {
		data := core.CardTemplateData{Elapsed: "1s"}
		raw := p.BuildRichCardWithTemplateData(core.CardStatusWorking, "", nil, "working", true, "", true, data)
		h, err := p.SendPreviewStart(ctx, replyContext{chatID: "oc_test"}, raw)
		if err != nil {
			t.Fatal(err)
		}
		_ = stub.take()
		if err := p.StreamRichCardText(ctx, h, "partial"); err != nil {
			t.Fatal(err)
		}
		_ = stub.take()
		data.Elapsed = "8s"
		raw = p.BuildRichCardWithTemplateData(status, "", nil, "final", false, "", true, data)
		if err := p.UpdateMessage(ctx, h, raw); err != nil {
			t.Fatal(err)
		}
		got := renderedCardFromCalls(t, stub.take())
		wantColor := "green"
		if status == core.CardStatusStopped {
			wantColor = "grey"
		}
		if _, color := templateHeader(t, got); color != wantColor {
			t.Fatalf("terminal color: %s", color)
		}
		if key, tag, _ := headerDecoration(t, got); key != "img_avatar" || tag != "8s" {
			t.Fatalf("terminal decoration lost: status=%s", status)
		}
	}
}

func TestCardHeaderExplicitRejectionOnly(t *testing.T) {
	p := &Platform{}
	p.SetCardTemplatesWithHeaderOptions("", "", 32, core.CardHeaderOptions{Style: "avatar", TagTemplate: "{{.Elapsed}}"})
	state := installTestAvatar(p, "img_avatar")
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "answer", false, "", true, core.CardTemplateData{Elapsed: "1s"})
	for _, err := range []error{context.DeadlineExceeded, errors.New("invalid img_key"), classifyFeishuCardAPIError("update", 2200, "invalid img_key"), fmt.Errorf("%w: %w", core.ErrMaybeDelivered, classifyFeishuCardAPIError("update", 230099, "invalid img_key")), classifyFeishuCardAPIError("update", 230099, "invalid body")} {
		if _, ok := p.withoutRejectedHeaderDecoration(raw, err); ok {
			t.Fatalf("unexpected retry for %v", err)
		}
	}
	if state.key() != "img_avatar" {
		t.Fatal("transient error invalidated avatar")
	}
	tagless, ok := p.withoutRejectedHeaderDecoration(raw, classifyFeishuCardAPIError("update", 230099, "invalid text_tag_list"))
	if !ok {
		t.Fatal("tag rejection not handled")
	}
	if key, tag, _ := headerDecoration(t, tagless); key != "img_avatar" || tag != "" {
		t.Fatal("tag rejection removed avatar")
	}
	reduced, ok := p.withoutRejectedHeaderDecoration(raw, classifyFeishuCardAPIError("update", 230099, "invalid img_key"))
	if !ok || state.key() != "" {
		t.Fatal("invalid key not removed")
	}
	if key, tag, _ := headerDecoration(t, reduced); key != "" || tag != "1s" {
		t.Fatal("avatar rejection removed tag")
	}
}

func TestCardHeaderBotNameSharedTemplates(t *testing.T) {
	p := &Platform{}
	p.rememberBotAvatarInfo(feishuBotInfo{OpenID: "bot-a", AppName: "松林的Hermes"})
	p.SetCardTemplatesWithHeaderOptions("{{.BotName}} {{.Summary}}", "{{.BotName}} · {{.StatusText}}", 32, core.CardHeaderOptions{Style: "legacy", TagTemplate: "{{.BotName}} {{.Agent}}"})
	data := core.CardTemplateData{Agent: "ACP", Lang: core.LangChinese}
	build := func() string {
		return p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "answer", false, "", true, data)
	}
	raw := build()
	if title, color := templateHeader(t, raw); title != "松林的Hermes · 已完成" || color != "green" {
		t.Fatalf("header=%s color=%s", title, color)
	}
	if key, tag, _ := headerDecoration(t, raw); key != "" || tag != "松林的Hermes ACP" {
		t.Fatalf("key=%s tag=%s", key, tag)
	}
	if got := templateSummary(t, raw); got != "松林的Hermes answer" {
		t.Fatalf("summary=%s", got)
	}
	if got := templateSummary(t, p.addCardSummary(buildCardJSON("answer"), "answer", data)); got != "松林的Hermes answer" {
		t.Fatalf("legacy summary=%s", got)
	}
	p.rememberBotAvatarInfo(feishuBotInfo{OpenID: "bot-a"})
	if p.botName() != "松林的Hermes" {
		t.Fatal("missing name discarded cache")
	}
	p.rememberBotAvatarInfo(feishuBotInfo{OpenID: "bot-a", AppName: "Renamed"})
	if p.botName() != "Renamed" {
		t.Fatal("rename not reflected")
	}
	p.rememberBotAvatarInfo(feishuBotInfo{OpenID: "bot-b"})
	if p.botName() != "" {
		t.Fatal("old name leaked to different bot")
	}
}

func TestCardHeaderAvatarGreenStatusPatch(t *testing.T) {
	p, stub := newCardkitStubPlatform(t)
	p.SetCardTemplatesWithHeaderOptions("{{.Summary}}", "{{.StatusText}}", 32, core.CardHeaderOptions{Style: "avatar", TagTemplate: "{{.Elapsed}}"})
	installTestAvatar(p, "img_avatar")
	ctx := context.Background()
	raw := p.BuildRichCardWithTemplateData(core.CardStatusWorking, "", nil, "working", true, "", true, core.CardTemplateData{Elapsed: "1s"})
	h, err := p.SendPreviewStart(ctx, replyContext{chatID: "oc_test"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	_ = stub.take()
	p.SetPreviewStatus(h, core.CardStatusDone)
	got := renderedCardFromCalls(t, stub.take())
	if _, color := templateHeader(t, got); color != "green" {
		t.Fatalf("completion color=%s", color)
	}
}

func TestCardHeaderDecorationUsesCurrentStatus(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options core.CardHeaderOptions
		key     string
		tag     string
	}{
		{"tag only", core.CardHeaderOptions{TagTemplate: "{{.Elapsed}}"}, "", "用时 1 秒"},
		{"avatar only", core.CardHeaderOptions{Style: "avatar"}, "img_avatar", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, stub := newCardkitStubPlatform(t)
			p.SetCardTemplatesWithHeaderOptions("", "", 32, tc.options)
			if tc.key != "" {
				installTestAvatar(p, tc.key)
			}
			ctx := context.Background()
			data := core.CardTemplateData{Lang: core.LangChinese, Elapsed: "用时 1 秒"}
			rc := p.WithCardTemplateData(replyContext{chatID: "oc_test"}, data)
			raw := p.BuildRichCardWithTemplateData(core.CardStatusWorking, "", nil, "live body", true, "", true, data)
			h, err := p.SendPreviewStart(ctx, rc, raw)
			if err != nil {
				t.Fatal(err)
			}
			_ = stub.take()
			for _, update := range []struct {
				status       core.CardStatus
				title, color string
			}{
				{core.CardStatusWaitingPermission, "等待授权", "yellow"},
				{core.CardStatusWorking, "处理中", "blue"},
				{core.CardStatusDone, "已完成", "green"},
				{core.CardStatusStopped, "已停止", "grey"},
				{core.CardStatusError, "失败", "red"},
			} {
				p.SetPreviewStatus(h, update.status)
				got := renderedCardFromCalls(t, stub.take())
				if title, color := templateHeader(t, got); title != update.title || color != update.color {
					t.Fatalf("status %s: got %q/%s, want %q/%s", update.status, title, color, update.title, update.color)
				}
				if key, tag, _ := headerDecoration(t, got); key != tc.key || tag != tc.tag {
					t.Fatalf("status %s: avatar=%q tag=%q", update.status, key, tag)
				}
				if !strings.Contains(got, "live body") {
					t.Fatal("status update lost the card body")
				}
			}
		})
	}
}

func TestCardHeaderCompactElapsedOnly(t *testing.T) {
	p := &Platform{}
	p.SetCardTemplatesWithHeaderOptions("{{.Summary}}", "{{.StatusText}}", 32, core.CardHeaderOptions{Style: "avatar", TagTemplate: `{{if .Elapsed}}{{if and (ge (len .Elapsed) 4) (eq (slice .Elapsed 0 4) "⏱ ")}}{{slice .Elapsed 4}}{{else}}{{.Elapsed}}{{end}}{{end}}`})
	installTestAvatar(p, "img_avatar")
	p.rememberBotAvatarInfo(feishuBotInfo{OpenID: "bot-a", AppName: "Hermes"})
	data := core.CardTemplateData{Elapsed: "⏱ 用时 6.5 秒", ToolCalls: 4, Lang: core.LangChinese}
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "answer", false, "", true, data)
	if title, color := templateHeader(t, raw); title != "已完成" || color != "green" {
		t.Fatalf("title=%s color=%s", title, color)
	}
	if key, tag, col := headerDecoration(t, raw); key != "img_avatar" || tag != "用时 6.5 秒" || col != "neutral" {
		t.Fatalf("key=%s tag=%s color=%s", key, tag, col)
	}
}
