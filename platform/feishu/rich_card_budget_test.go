package feishu

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

func TestRichCardBudgetIndependentLimits(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact", ToolMaxSteps: 50, ThinkingMaxSteps: 50})
	start := time.Now()
	var steps []core.ToolStep
	for i := 0; i < 50; i++ {
		steps = append(steps, core.ToolStep{Kind: core.ToolStepKindThinking, Summary: fmt.Sprintf("reason-%02d", i)})
		step := core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Summary: fmt.Sprintf("tool-%02d", i), Done: true, Status: "completed", StartedAt: start, FinishedAt: start.Add(time.Second)}
		if i == 0 {
			step.Status = "failed"
			step.Result = "ERROR-PIN"
		}
		steps = append(steps, step)
	}
	for _, status := range []core.CardStatus{core.CardStatusDone, core.CardStatusStopped, core.CardStatusError, core.CardStatusWorking} {
		for _, body := range []string{"完整正文", strings.Repeat("答", 7800)} {
			raw := p.BuildRichCardWithTemplateData(status, "", steps, body, status == core.CardStatusWorking, "FOOTER-PRESERVE", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 50, TurnStartedAt: start})
			usage, ok := measureRichCard([]byte(raw), true)
			if !ok || !usage.fits() {
				t.Fatalf("status=%s budget exceeded: %+v", status, usage)
			}
			if !strings.Contains(raw, body) || !strings.Contains(raw, "FOOTER-PRESERVE") || !strings.Contains(raw, "执行过程 · 50 步") {
				t.Fatalf("lost body, footer or count: bytes=%d", len(raw))
			}
			if !strings.Contains(raw, "ERROR-PIN") {
				t.Fatal("newest failure lost despite available budget")
			}
			if body == "完整正文" {
				for _, panel := range collectCardPanels(t, raw) {
					elements, _ := panel["elements"].([]any)
					for _, v := range elements {
						elem, _ := v.(map[string]any)
						if elem["tag"] == "column_set" {
							cols, _ := elem["columns"].([]any)
							if len(cols) != 2 {
								t.Fatalf("expected two columns, got %d", len(cols))
							}
						}
					}
				}
				t.Logf("status=%s total=%+v activity=%+v tools=%+v", status, usage.total, usage.activity, usage.tool)
			}
		}
	}
}

func TestRichCardBudgetSplitEscapedBody(t *testing.T) {
	p := &Platform{}
	body := strings.Repeat("答<&", 12000)
	parts := p.SplitMarkdownByTables(body)
	if len(parts) < 2 {
		t.Fatal("expected body split")
	}
	if strings.Join(parts, "") != body {
		t.Fatal("split lost or altered long single-line answer")
	}
	for _, part := range parts {
		raw := p.BuildRichCard(core.CardStatusDone, "", nil, part, false, "footer")
		if err := richCardLocalCapacityError(raw); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRichCardBudgetCapacityFallback(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact"})
	steps := []core.ToolStep{{Kind: core.ToolStepKindTool, Name: "Bash", Summary: "exit 7", Done: true, Status: "failed", Result: "Exit Code: 7"}}
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "ANSWER", false, "FOOTER", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 1})
	reject := &feishuCardAPIError{Code: 300305, Msg: "ErrMsg: element exceeds the limit;"}
	if !errors.Is(reject, core.ErrCardCapacityExceeded) {
		t.Fatal("wrong error classification")
	}
	calls := 0
	reduced, err := retryReducedRichCard(raw, reject, func(candidate string) error {
		calls++
		if candidate == raw || !strings.Contains(candidate, "ANSWER") || !strings.Contains(candidate, "FOOTER") || !strings.Contains(candidate, "执行过程 · 1 步") {
			t.Fatal("retry lost fixed content or counts")
		}
		if len(collectCardPanels(t, candidate)) != 0 {
			t.Fatal("activity panel not reduced")
		}
		return nil
	})
	if err != nil || calls != 1 || reduced == raw {
		t.Fatalf("retry failed: %d %v", calls, err)
	}
	network := errors.New("connection reset")
	_, err = retryReducedRichCard(raw, network, func(string) error { t.Fatal("ambiguous error retried"); return nil })
	if !errors.Is(err, network) {
		t.Fatal(err)
	}
	var sent []string
	calls = 0
	err = sendRichCardWithCapacityFallback(raw, func(candidate string) error { calls++; return reject }, func(plain string) error { sent = append(sent, plain); return nil })
	if err != nil || calls != 3 || len(sent) != 1 || !strings.Contains(sent[0], "ANSWER") || !strings.Contains(sent[0], "FOOTER") {
		t.Fatalf("plain fallback failed: calls=%d sent=%v err=%v", calls, sent, err)
	}
	calls = 0
	err = sendRichCardWithCapacityFallback(raw, func(string) error { calls++; return network }, func(string) error { t.Fatal("ambiguous send retried"); return nil })
	if calls != 1 || !errors.Is(err, network) {
		t.Fatal("unexpected retry")
	}
	// The streaming estimator includes the accepted card's fixed components.
	b, _ := json.Marshal("ANSWER")
	if richCardStreamFixedBytes(raw)+len(b) != len(raw) {
		t.Fatal("wrong streaming byte estimate")
	}
}

func TestRichCardBudgetRejectOversizeBeforeSend(t *testing.T) {
	p := &Platform{}
	body := strings.Repeat("正文", 6000)
	raw := p.BuildRichCard(core.CardStatusDone, "", nil, body, false, "footer")
	if !errors.Is(richCardLocalCapacityError(raw), core.ErrCardCapacityExceeded) {
		t.Fatal("expected local budget rejection")
	}
	var sent []string
	err := sendRichCardWithCapacityFallback(raw, func(string) error { t.Fatal("oversize card reached API"); return nil }, func(plain string) error { sent = append(sent, plain); return nil })
	if err != nil || !strings.Contains(strings.Join(sent, ""), body) || !strings.Contains(strings.Join(sent, ""), "footer") {
		t.Fatalf("oversize delivery lost answer: %v", err)
	}
}

func TestRichCardBudgetAcrossActivityStyles(t *testing.T) {
	p := &Platform{}
	var steps []core.ToolStep
	for i := 0; i < 50; i++ {
		steps = append(steps, core.ToolStep{Kind: core.ToolStepKindThinking, Summary: strings.Repeat("思", 100)})
		steps = append(steps, core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Summary: strings.Repeat("参", 300), Result: strings.Repeat("错", 100), Status: "failed", Done: true})
	}
	for _, style := range []string{"compact", "legacy"} {
		p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: style, ToolMaxSteps: 50, ThinkingMaxSteps: 50})
		for _, countsOnly := range []bool{false, true} {
			raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "BODY-KEEP", false, "FOOTER-KEEP", countsOnly, core.CardTemplateData{ToolCalls: 50, ThinkingEvents: 5000})
			u, ok := measureRichCard([]byte(raw), !countsOnly)
			if !ok || !u.fits() || !strings.Contains(raw, "BODY-KEEP") || !strings.Contains(raw, "FOOTER-KEEP") {
				t.Fatalf("style=%s countsOnly=%t usage=%+v", style, countsOnly, u)
			}
			if countsOnly && u.activity.elements != 0 {
				t.Fatal("counts-only unexpectedly rendered panels")
			}
			t.Logf("style=%s countsOnly=%t total=%+v activity=%+v tools=%+v", style, countsOnly, u.total, u.activity, u.tool)
		}
	}
}
