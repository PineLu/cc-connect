package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func templateCard(t *testing.T, card string) map[string]any {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(card), &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func templateSummary(t *testing.T, card string) string {
	t.Helper()
	decoded := templateCard(t, card)
	config, _ := decoded["config"].(map[string]any)
	summary, _ := config["summary"].(map[string]any)
	value, _ := summary["content"].(string)
	return value
}

func templateHeader(t *testing.T, card string) (string, string) {
	t.Helper()
	decoded := templateCard(t, card)
	header, _ := decoded["header"].(map[string]any)
	title, _ := header["title"].(map[string]any)
	text, _ := title["content"].(string)
	color, _ := header["template"].(string)
	return text, color
}

func TestCardTemplateRichTurnMetadata(t *testing.T) {
	p := &Platform{}
	p.SetCardTemplates("{{.Agent}} · {{.Model}} · {{.Effort}} · {{.Ctx}} · {{.Elapsed}} · {{.FirstLine}}", "{{.StatusText}} {{.Elapsed}} {{.Tools}} {{.Thinking}}", 64)
	data := core.CardTemplateData{Agent: "Hermes", Model: "model-a", Effort: "high", Ctx: "18", Elapsed: "12s", ToolCalls: 3, ThinkingEvents: 5, Lang: core.LangEnglish}
	for _, counts := range []bool{false, true} {
		for _, tc := range []struct {
			status       core.CardStatus
			streaming    bool
			title, color string
		}{
			{core.CardStatusWorking, true, "Working 12s 3 5", "blue"},
			{core.CardStatusDone, false, "Done 12s 3 5", "green"},
			{core.CardStatusError, false, "Error 12s 3 5", "red"},
			{core.CardStatusStopped, false, "Stopped 12s 3 5", "grey"},
		} {
			t.Run(fmt.Sprintf("%s/counts=%t", tc.status, counts), func(t *testing.T) {
				card := p.BuildRichCardWithTemplateData(tc.status, "not elapsed", nil, "# **Result**", tc.streaming, "arbitrary custom footer", counts, data)
				if got := templateSummary(t, card); got != "Hermes · model-a · high · 18 · 12s · Result" {
					t.Fatalf("summary=%q", got)
				}
				if title, color := templateHeader(t, card); title != tc.title || color != tc.color {
					t.Fatalf("title=%q color=%q", title, color)
				}
			})
		}
	}
	// Summary must not be duplicated in the default counts-only header.
	p.SetCardTemplates("{{.Summary}}", "", 32)
	card := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "Result", false, "", true, data)
	if title, _ := templateHeader(t, card); title != "Done" {
		t.Fatalf("title=%q", title)
	}
	if got := templateSummary(t, card); got != "Result" {
		t.Fatalf("summary=%q", got)
	}
}

func TestCardTemplateFallbackAndReload(t *testing.T) {
	p := &Platform{}
	data := core.CardTemplateData{Agent: "Hermes", Elapsed: "12s"}
	render := func() string {
		return p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "**Result**", false, "", true, data)
	}
	for _, summary := range []string{"", "{{.Unknown}}", "{{", "{{if .Model}}{{.Model}}{{end}}"} {
		p.SetCardTemplates(summary, "{{.Elapsed}}", 32)
		card := render()
		if got := templateSummary(t, card); got != "Done · Result" {
			t.Fatalf("fallback summary=%q template=%q", got, summary)
		}
		if title, _ := templateHeader(t, card); title != "12s" {
			t.Fatalf("title=%q", title)
		}
	}
	p.SetCardTemplates("{{", "{{", 32)
	card := render()
	if title, _ := templateHeader(t, card); title != "Done · Result" {
		t.Fatalf("invalid templates: title=%q", title)
	}
	if got := templateSummary(t, card); got != "" {
		t.Fatalf("unexpected summary=%q", got)
	}
	p.SetCardTemplates("{{.Summary}}", "{{.StatusText}}", 32)
	// Oversize body takes the rich fallback path. Keep preview metadata.
	card = p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "Result\n"+strings.Repeat("x", maxRichCardJSONBytes+200), false, "", true, data)
	if got := templateSummary(t, card); got != "Result" {
		t.Fatalf("oversize fallback summary=%q", got)
	}
	p.SetCardTemplates("", "", 32)
	if got := templateSummary(t, render()); got != "" {
		t.Fatalf("disabled summary=%q", got)
	}
}

func TestCardTemplateConcurrentTurns(t *testing.T) {
	p := &Platform{}
	p.SetCardTemplates("{{.Agent}}/{{.Model}}/{{.Ctx}}/{{.Summary}}", "{{.Elapsed}}", 32)
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			data := core.CardTemplateData{Agent: fmt.Sprintf("agent%d", i), Model: fmt.Sprintf("model%d", i), Ctx: fmt.Sprint(i), Elapsed: fmt.Sprintf("%ds", i)}
			card := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", nil, "answer", false, "", true, data)
			var decoded struct {
				Config struct{ Summary struct{ Content string } }
				Header struct{ Title struct{ Content string } }
			}
			if err := json.Unmarshal([]byte(card), &decoded); err != nil {
				t.Error(err)
				return
			}
			want := fmt.Sprintf("agent%d/model%d/%d/answer", i, i, i)
			if decoded.Config.Summary.Content != want || decoded.Header.Title.Content != data.Elapsed {
				t.Errorf("turn %d: %+v", i, decoded)
			}
		}(i)
	}
	wg.Wait()
}

func renderedCardFromCalls(t *testing.T, calls []cardkitCall) string {
	t.Helper()
	for _, call := range calls {
		if call.method == http.MethodPatch {
			if card, ok := call.body["content"].(string); ok {
				return card
			}
		}
		if call.method == http.MethodPut {
			if body, ok := call.body["card"].(map[string]any); ok {
				if card, ok := body["data"].(string); ok {
					return card
				}
			}
		}
	}
	t.Fatalf("no full card update: %+v", calls)
	return ""
}

func TestCardTemplateLegacyFooterFinalization(t *testing.T) {
	for _, cardID := range []string{"", "card_1"} {
		t.Run("cardID="+cardID, func(t *testing.T) {
			p, stub := newCardkitStubPlatform(t)
			p.SetCardTemplates("{{.Agent}}/{{.Model}}/{{.Ctx}}/{{.Elapsed}}/{{.Summary}}", "{{.StatusText}}", 32)
			h := &feishuPreviewHandle{messageID: "om_test", chatID: "oc_test", cardID: cardID}
			data := core.CardTemplateData{Agent: "Hermes", Model: "model-a", Ctx: "20", Elapsed: "2s"}
			ctx := core.WithCardTemplateData(context.Background(), data)
			if err := p.UpdateMessage(ctx, h, "**Initial**"); err != nil {
				t.Fatal(err)
			}
			if got := templateSummary(t, renderedCardFromCalls(t, stub.take())); got != "Hermes/model-a/20/2s/Initial" {
				t.Fatal(got)
			}
			data.Elapsed = "12s"
			ctx = core.WithCardTemplateData(context.Background(), data)
			if err := p.UpdateMessageWithStatusFooter(ctx, h, "**Final**", "footer"); err != nil {
				t.Fatal(err)
			}
			card := renderedCardFromCalls(t, stub.take())
			if got := templateSummary(t, card); got != "Hermes/model-a/20/12s/Final" {
				t.Fatal(got)
			}
			if !strings.Contains(card, "footer") {
				t.Fatal("footer lost")
			}
			if _, exists := templateCard(t, card)["header"]; exists {
				t.Fatal("legacy card acquired a header")
			}
			if err := p.UpdateMessageWithStatusFooter(ctx, h, "**Final**", "footer"); err != nil {
				t.Fatal(err)
			}
			if calls := stub.take(); len(calls) != 0 {
				t.Fatalf("identical card updated: %+v", calls)
			}
			data.Model = "model-b"
			ctx = core.WithCardTemplateData(context.Background(), data)
			if err := p.UpdateMessageWithStatusFooter(ctx, h, "**Final**", "footer"); err != nil {
				t.Fatal(err)
			}
			if got := templateSummary(t, renderedCardFromCalls(t, stub.take())); got != "Hermes/model-b/20/12s/Final" {
				t.Fatal(got)
			}
			// Durable delivery must retain a value snapshot, not a shared session pointer.
			encoded, err := p.EncodeReplyCtx(p.WithCardTemplateData(replyContext{chatID: "oc_test", threadID: "omt_test"}, data))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := p.DecodeReplyCtx(encoded)
			if err != nil {
				t.Fatal(err)
			}
			if rc := decoded.(replyContext); rc.threadID != "omt_test" || rc.templateData == nil || *rc.templateData != data {
				t.Fatalf("bad snapshot: %+v", rc)
			}
		})
	}
}

func TestCardTemplateProgressEntityIncrementalSummary(t *testing.T) {
	p, stub := newCardkitStubPlatform(t)
	p.SetCardTemplates("{{.Agent}}/{{.Model}}/{{.Elapsed}}", "", 32)
	data := core.CardTemplateData{Agent: "Hermes", Model: "model-a", Elapsed: "1s"}
	ctx := core.WithCardTemplateData(context.Background(), data)
	handle, err := p.SendPreviewStart(ctx, replyContext{chatID: "oc_chat"}, progressContent(stubThink))
	if err != nil {
		t.Fatal(err)
	}
	calls := stub.take()
	found := false
	for _, call := range calls {
		if call.method == http.MethodPost && call.path == "/open-apis/cardkit/v1/cards" {
			card, ok := call.body["data"].(string)
			if !ok {
				t.Fatalf("missing create data: %+v", call.body)
			}
			if got := templateSummary(t, card); got != "Hermes/model-a/1s" {
				t.Fatalf("initial summary=%q", got)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing card create")
	}
	data.Elapsed = "12s"
	ctx = core.WithCardTemplateData(context.Background(), data)
	final := core.BuildProgressCardPayloadV2([]core.ProgressCardEntry{stubThink, stubPwd}, false, "Codex", core.LangChinese, core.ProgressCardStateCompleted)
	if err := p.UpdateMessage(ctx, handle, final); err != nil {
		t.Fatal(err)
	}
	batches := batchCalls(t, stub.take())
	if len(batches) != 1 {
		t.Fatalf("want one batch, got %d", len(batches))
	}
	actions, _ := batches[0].body["actions"].(string)
	if !strings.Contains(actions, "Hermes/model-a/12s") {
		t.Fatalf("summary not updated: %s", actions)
	}
	p.SetCardTemplates("", "", 32)
	if err := p.UpdateMessage(ctx, handle, final); err != nil {
		t.Fatal(err)
	}
	batches = batchCalls(t, stub.take())
	if len(batches) != 1 || !strings.Contains(batches[0].body["actions"].(string), "Codex · 已完成") {
		t.Fatalf("default summary not restored: %+v", batches)
	}
}

func TestCardTemplateUnifiedDedup(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("templates=%t", enabled), func(t *testing.T) {
			p, stub := newCardkitStubPlatform(t)
			if enabled {
				p.SetCardTemplates("{{.Summary}}", "", 32)
			}
			h := &feishuPreviewHandle{messageID: "om_test", chatID: "oc_test", cardID: "card_1"}
			ctx := context.Background()
			if err := p.UpdateMessageWithStatusFooter(ctx, h, "Answer", "footer"); err != nil {
				t.Fatal(err)
			}
			_ = renderedCardFromCalls(t, stub.take())
			if err := p.UpdateMessageWithStatusFooter(ctx, h, "Answer", "footer"); err != nil {
				t.Fatal(err)
			}
			if calls := stub.take(); len(calls) != 0 {
				t.Fatalf("duplicate footer update: %+v", calls)
			}
			if err := p.UpdateMessage(ctx, h, "intermediate"); err != nil {
				t.Fatal(err)
			}
			_ = renderedCardFromCalls(t, stub.take())
			if err := p.UpdateMessage(ctx, h, "intermediate"); err != nil {
				t.Fatal(err)
			}
			calls := stub.take()
			if enabled {
				if len(calls) != 0 {
					t.Fatalf("duplicate template update: %+v", calls)
				}
			} else {
				_ = renderedCardFromCalls(t, calls)
			}
			if err := p.UpdateMessageWithStatusFooter(ctx, h, "Answer", "footer"); err != nil {
				t.Fatal(err)
			}
			card := renderedCardFromCalls(t, stub.take())
			if !strings.Contains(card, "footer") {
				t.Fatal("footer not restored after ordinary update")
			}
			if enabled {
				if err := p.StreamRichCardText(ctx, h, "changed body"); err != nil {
					t.Fatal(err)
				}
				_ = stub.take()
				if err := p.UpdateMessageWithStatusFooter(ctx, h, "Answer", "footer"); err != nil {
					t.Fatal(err)
				}
				_ = renderedCardFromCalls(t, stub.take())
			}
		})
	}
}

func TestCardTemplateWaitingPermissionStatus(t *testing.T) {
	p := &Platform{}
	p.SetCardTemplates("{{.Summary}}", "{{.Status}}|{{.StatusText}} · {{.Tools}} · {{.Elapsed}}", 64)
	data := core.CardTemplateData{
		ToolCalls: 106,
		Elapsed:   "4分26秒",
		Lang:      core.LangChinese,
	}
	card := p.BuildRichCardWithTemplateData(core.CardStatusWaitingPermission, "", nil, "Before permission", true, "", false, data)
	if title, color := templateHeader(t, card); title != "waiting_permission|等待授权 · 106 · 4分26秒" || color != "yellow" {
		t.Fatalf("waiting header=%q color=%q", title, color)
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(card), &payload); err != nil {
		t.Fatal(err)
	}
	body := payload["body"].(map[string]any)
	elements := body["elements"].([]any)
	for _, raw := range elements {
		element := raw.(map[string]any)
		if element["tag"] == "collapsible_panel" {
			t.Fatalf("waiting card should not show an empty reasoning panel: %#v", element)
		}
	}
}
