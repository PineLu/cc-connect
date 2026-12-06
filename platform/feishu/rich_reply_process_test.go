package feishu

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestFoldRichReplyProcessAndCapacityFallback(t *testing.T) {
	const first = "Checking the source."
	const second = "Comparing the result.\n\n"
	const progress = first + second
	const final = "**Conclusion:** confirmed."
	p := &Platform{}
	raw := buildRichCard(core.CardStatusDone, "", nil, progress+final, false, "original footer")
	folded := p.FoldRichReplyProcess(raw, []string{first, second}, final)
	if folded == raw {
		t.Fatal("valid prose was not folded")
	}
	_, elements, ok := decodeRichCard([]byte(folded))
	if !ok {
		t.Fatal("invalid folded card")
	}
	main, _ := richCardMainText(elements)
	if main["content"] != final || !strings.Contains(folded, "original footer") {
		t.Fatal("body or footer changed")
	}
	for i, elem := range elements {
		node, _ := elem.(map[string]any)
		if node["element_id"] == richCardMainTextElementID {
			if i == 0 {
				t.Fatal("missing process panel before body")
			}
			panel, _ := elements[i-1].(map[string]any)
			if panel["tag"] != "collapsible_panel" || panel["expanded"] != false {
				t.Fatal("process is not collapsed")
			}
			children, _ := panel["elements"].([]any)
			if len(children) != 2 {
				t.Fatalf("expected two separate Markdown components, got %d", len(children))
			}
			for j, want := range []string{first, second} {
				part := children[j].(map[string]any)
				if part["tag"] != "markdown" || part["content"] != want {
					t.Fatalf("process segment %d was not preserved: %+v", j, part)
				}
			}
		}
	}
	got, err := retryReducedRichCard(folded, core.ErrCardCapacityExceeded, func(retry string) error {
		if strings.Contains(retry, richReplyProcessTextID) || !strings.Contains(retry, "original footer") {
			t.Fatal("first retry did not restore normal layout")
		}
		_, ns, _ := decodeRichCard([]byte(retry))
		text, _ := richCardMainText(ns)
		if text["content"] != progress+final {
			t.Fatalf("retry lost text: %q", text["content"])
		}
		return nil
	})
	if err != nil || got == folded {
		t.Fatal("capacity retry failed to unfold")
	}
	var sent []string
	err = sendRichCardWithCapacityFallback(folded, func(string) error { return core.ErrCardCapacityExceeded }, func(s string) error { sent = append(sent, s); return nil })
	if err != nil || !strings.Contains(strings.Join(sent, ""), progress+final) {
		t.Fatal("plain fallback lost text")
	}
	calls := 0
	other := errors.New("ambiguous delivery")
	if _, err = retryReducedRichCard(folded, other, func(string) error { calls++; return nil }); err != other || calls != 0 {
		t.Fatal("unexpected resend")
	}
}

func TestFoldRichReplyProcessFollowsReasoningAndTools(t *testing.T) {
	const progress = "Checking the source.\n\n"
	const final = "**Conclusion:** confirmed."
	steps := []core.ToolStep{
		{Kind: core.ToolStepKindThinking, Summary: "Reasoning"},
		{Kind: core.ToolStepKindTool, Name: "Bash", Summary: "printf ok", Done: true},
	}
	p := &Platform{}
	raw := buildRichCard(core.CardStatusDone, "", steps, progress+final, false, "footer")
	_, elements, ok := decodeRichCard([]byte(p.FoldRichReplyProcess(raw, []string{progress}, final)))
	if !ok || len(elements) < 4 {
		t.Fatal("expected three panels and a body")
	}
	for i, want := range []string{"Reasoning (1)", "Tools (1)", "Process output · 1 segments"} {
		panel, _ := elements[i].(map[string]any)
		header, _ := panel["header"].(map[string]any)
		title, _ := header["title"].(map[string]any)
		if panel["tag"] != "collapsible_panel" || panel["expanded"] != false || title["content"] != want {
			t.Fatalf("panel %d = %v; want collapsed %q", i, title["content"], want)
		}
	}
	body, _ := elements[3].(map[string]any)
	if body["element_id"] != richCardMainTextElementID || body["content"] != final {
		t.Fatal("final answer should be visible immediately after the panels")
	}
}

func TestFoldRichReplyProcessKeepsOriginalOnUnsafeSplit(t *testing.T) {
	p := &Platform{}
	for _, tc := range []struct{ name, process, final, body string }{
		{"different body", "checking\n", "conclusion", "rendered image"},
		{"open fence", "before\n```go\n", "line\n```", "before\n```go\nline\n```"},
		{"budget", strings.Repeat("x", maxRichCardJSONBytes*richActivityBudgetPercent/100), "\nfinal", strings.Repeat("x", maxRichCardJSONBytes*richActivityBudgetPercent/100) + "\nfinal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := buildRichCard(core.CardStatusDone, "", nil, tc.body, false, "")
			if p.FoldRichReplyProcess(raw, []string{tc.process}, tc.final) != raw {
				t.Fatal("unsafe split should preserve original")
			}
		})
	}
}

func TestFoldedProcessElementIDFitsCardKit(t *testing.T) {
	if len(richReplyProcessTextID) > 20 || !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`).MatchString(richReplyProcessTextID) {
		t.Fatalf("invalid CardKit element ID: %q", richReplyProcessTextID)
	}
}

func TestFoldRichReplyProcessNormalizesMentionsLikeFullCard(t *testing.T) {
	p := &Platform{}
	const final = "结果：<at user_id=\"ou_final\">Reviewer</at>\n\n`<at user_id=\"ou_example\">example</at>`"
	process := []string{"开始排查。", "已同步 <at user_id=\"ou_process\">Operator</at>。\n\n"}
	full := strings.Join(process, "") + final
	resolved := p.ResolveRichCardMarkdown(context.Background(), full, true)
	raw := p.BuildRichCard(core.CardStatusDone, "", nil, resolved, false, "original footer")
	folded := p.FoldRichReplyProcess(raw, process, final)
	if folded == raw || !strings.Contains(folded, "original footer") {
		t.Fatal("mention conversion prevented lossless folding")
	}
	_, elems, _ := decodeRichCard([]byte(folded))
	main, _ := richCardMainText(elems)
	finalBody := main["content"].(string)
	if !strings.Contains(finalBody, "<at id=ou_final></at>") ||
		!strings.Contains(finalBody, `<at user_id="ou_example">example</at>`) {
		t.Fatal("mention or literal code example changed")
	}
	_, origElems, _ := decodeRichCard([]byte(raw))
	origMain, _ := richCardMainText(origElems)
	if _, ok := unfoldRichReplyProcess(elems); !ok || main["content"] != origMain["content"] {
		t.Fatal("budget fallback would change the rendered body")
	}
}
