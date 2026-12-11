package feishu

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

func TestRichToolDisplayCompactLanguageAndState(t *testing.T) {
	p := &Platform{}
	p.SetLocalizer(core.NewI18n(core.LangChinese).T)
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Language: "en", Style: "compact", ToolMaxSteps: 3, ThinkingMaxSteps: 1})
	started := time.Date(2026, 12, 4, 21, 50, 1, 0, time.Local)
	yes, no := true, false
	steps := []core.ToolStep{
		{Kind: core.ToolStepKindThinking, Summary: "old thought"},
		{Kind: core.ToolStepKindThinking, Summary: "latest thought"},
		{Kind: core.ToolStepKindTool, Name: "Bash", Summary: "old command"},
		{Kind: core.ToolStepKindTool, Name: "Read", Summary: "file.go", Success: &yes, Done: true, Result: "SUCCESS_OUTPUT_HIDE", StartedAt: started, FinishedAt: started.Add(200 * time.Millisecond)},
		{Kind: core.ToolStepKindTool, Name: "Bash", Summary: "go test ./...", Success: &no, Done: true, Result: "FAIL: test", StartedAt: started, FinishedAt: started.Add(2300 * time.Millisecond)},
		{Kind: core.ToolStepKindTool, Name: "Edit", Summary: "another.go", StartedAt: started},
	}
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 4, TurnStartedAt: started.Add(-12 * time.Second)})
	panels := collectCardPanels(t, raw)
	if len(panels) != 2 || cardPanelTitle(panels[0]) != "思考过程 · 2次" || cardPanelTitle(panels[1]) != "执行过程 · 4 步" {
		t.Fatalf("incorrect panels: %s", raw)
	}
	for _, want := range []string{"Read", "Run tests", "Edit", "+12s · 200ms", "+12s · 2.3s", "✓", "✕", "FAIL: test", "已隐藏 1 步", "latest thought", "column_set"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q: %s", want, raw)
		}
	}
	for _, bad := range []string{"old command", "old thought", "SUCCESS_OUTPUT_HIDE", "status: ok", "21:50:01", "? 未知"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("unexpected %q: %s", bad, raw)
		}
	}
	if !panelContains(t, panels[1], `\u003e?\u003c/font\u003e`) {
		t.Fatalf("uncompleted tool must remain unknown after final: %s", raw)
	}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Language: "zh", Style: "legacy", ToolMaxSteps: 10, ThinkingMaxSteps: 10})
	raw = p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangEnglish, ToolCalls: 4})
	for _, want := range []string{"Tools (4)", "读取文件", "执行测试", "SUCCESS_OUTPUT_HIDE", "status: failed"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("legacy missing %q: %s", want, raw)
		}
	}
}

func TestRichToolDisplayPreparesBeforeTruncation(t *testing.T) {
	p := &Platform{}
	summary, title, icon := p.PrepareRichToolInput("Bash", `{"command":"go test ./platform/feishu","cwd":"/tmp","description":"long explanation"}`, 20)
	if title != "Run tests" || icon != "list-check_outlined" || !strings.Contains(summary, "go test") || strings.Contains(summary, `{"command"`) {
		t.Fatalf("classification or detail lost: %q %q %q", summary, title, icon)
	}
	summary, title, _ = p.PrepareRichToolInput("Read", `{"file_path":"foo.go","offset":1,"limit":20}`, 100)
	if title != "Read" || !strings.Contains(summary, "foo.go") {
		t.Fatalf("read detail lost: %q %q", summary, title)
	}
}

func TestRichToolDisplayCompressionPreservesTotals(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact", Language: "inherit", ToolMaxSteps: 50, ThinkingMaxSteps: 50})
	var steps []core.ToolStep
	for i := 0; i < 55; i++ {
		steps = append(steps, core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Summary: fmt.Sprintf("command-%02d %s", i, strings.Repeat("中", 450)), Status: "failed", Done: true, Result: strings.Repeat("错", 450)})
	}
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 55})
	if len(raw) > maxRichCardJSONBytes {
		t.Fatalf("card bytes=%d", len(raw))
	}
	panels := collectCardPanels(t, raw)
	if len(panels) != 1 || cardPanelTitle(panels[0]) != "执行过程 · 55 步" {
		t.Fatalf("lost original count: %s", raw)
	}
	visible := 0
	for i := 0; i < 55; i++ {
		if strings.Contains(raw, fmt.Sprintf("command-%02d", i)) {
			visible++
		}
	}
	if visible == 0 || visible > 50 || !strings.Contains(raw, fmt.Sprintf("已隐藏 %d 步", 55-visible)) {
		t.Fatalf("visible=%d; wrong hidden count: %s", visible, raw)
	}
}

func TestRichToolDisplayAllDescriptorTranslations(t *testing.T) {
	if len(richToolTitleKeys) != 33 {
		t.Fatalf("translation count = %d", len(richToolTitleKeys))
	}
	for _, d := range toolDescriptors {
		if _, ok := richToolTitleKeys[d.Title]; !ok {
			t.Fatalf("missing %s", d.Title)
		}
	}
	for title, key := range richToolTitleKeys {
		for _, lang := range []core.Language{core.LangEnglish, core.LangChinese, core.LangTraditionalChinese, core.LangJapanese, core.LangSpanish} {
			got := core.NewI18n(lang).T(key)
			if got == "" || got == string(key) {
				t.Fatalf("missing %s %s", title, lang)
			}
		}
	}
}

func TestRichToolPreservesOlderFailureWithinWindow(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact", ToolMaxSteps: 10, ThinkingMaxSteps: 10})
	var steps []core.ToolStep
	for i := 0; i < 22; i++ {
		step := core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Summary: fmt.Sprintf("call-%02d", i), Status: "completed", Done: true}
		if i == 1 || i == 3 {
			step.Status = "failed"
			step.Result = fmt.Sprintf("FAILURE-%02d", i)
		}
		steps = append(steps, step)
	}
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 22})
	panels := collectCardPanels(t, raw)
	if len(panels) != 1 || cardPanelTitle(panels[0]) != "执行过程 · 22 步" {
		t.Fatalf("wrong title: %s", raw)
	}
	for _, want := range []string{"call-03", "FAILURE-03", "call-13", "call-21", "已隐藏 12 步"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %s: %s", want, raw)
		}
	}
	for _, bad := range []string{"call-01", "FAILURE-01", "call-12", "已隐藏前"} {
		if strings.Contains(raw, bad) {
			t.Fatalf("unexpected %s: %s", bad, raw)
		}
	}
	if strings.Index(raw, "call-03") >= strings.Index(raw, "call-13") {
		t.Fatal("failure changed chronological order")
	}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact", ToolMaxSteps: 1})
	raw = p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 22})
	if !strings.Contains(raw, "FAILURE-03") || !strings.Contains(raw, "已隐藏 21 步") || strings.Contains(raw, "call-21") {
		t.Fatalf("single slot failed: %s", raw)
	}
}

func TestRichToolCompressTextBeforeRemovingRows(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact", ToolMaxSteps: 10, ThinkingMaxSteps: 10})
	var steps []core.ToolStep
	for i := 0; i < 12; i++ {
		step := core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Summary: fmt.Sprintf("row-%02d %s", i, strings.Repeat("参", 1450)), Status: "completed", Done: true}
		if i == 0 {
			step.Status = "failed"
			step.Result = "ERROR-PIN " + strings.Repeat("错", 800)
		}
		steps = append(steps, step)
	}
	raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 12})
	if len(raw) > maxRichCardJSONBytes || !strings.Contains(raw, "已隐藏 2 步") || !strings.Contains(raw, "ERROR-PIN") || !strings.Contains(raw, "执行过程 · 12 步") {
		t.Fatalf("content-only compression did not retain configured window: bytes=%d %s", len(raw), raw)
	}
	for i := 3; i < 12; i++ {
		if !strings.Contains(raw, fmt.Sprintf("row-%02d", i)) {
			t.Fatalf("ordinary row %d removed before shortening", i)
		}
	}
	if !strings.Contains(raw, strings.Repeat("错", 200)) {
		t.Fatal("failure result was cut to ordinary text limit")
	}
	// For a larger window the card must eventually remove rows, but it still
	// keeps the old failure rather than replacing it with recent successes.
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact", ToolMaxSteps: 50, ThinkingMaxSteps: 50})
	for i := 12; i < 65; i++ {
		steps = append(steps, core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Summary: fmt.Sprintf("row-%02d %s", i, strings.Repeat("长", 1300)), Status: "completed", Done: true})
	}
	raw = p.BuildRichCardWithTemplateData(core.CardStatusDone, "", steps, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 65})
	visible := 0
	for i := 0; i < 65; i++ {
		if strings.Contains(raw, fmt.Sprintf("row-%02d", i)) {
			visible++
		}
	}
	if len(raw) > maxRichCardJSONBytes || visible >= 50 || visible < 1 || !strings.Contains(raw, "ERROR-PIN") || !strings.Contains(raw, "执行过程 · 65 步") || !strings.Contains(raw, fmt.Sprintf("已隐藏 %d 步", 65-visible)) {
		t.Fatalf("failed budget selection: visible=%d bytes=%d %s", visible, len(raw), raw)
	}
}

func TestRichToolStoppedUnknownWithProvisionalSuccess(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact"})
	yes := true
	zero := 0
	at := time.Date(2026, 12, 4, 21, 50, 1, 0, time.Local)
	step := core.ToolStep{Kind: core.ToolStepKindTool, Name: "Bash", Status: "in_progress", Success: &yes, ExitCode: &zero, StartedAt: at}
	for _, stream := range []bool{false, true} {
		raw := p.BuildRichCardWithTemplateData(core.CardStatusStopped, "", []core.ToolStep{step}, "answer", stream, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 1, TurnStartedAt: at.Add(-65 * time.Second)})
		if !strings.Contains(raw, `\u003e?\u003c/font\u003e`) || !strings.Contains(raw, "+1m05s · ") || strings.Contains(raw, "✓") || strings.Contains(raw, "✕") || strings.Contains(raw, "ms") {
			t.Fatalf("false terminal outcome or duration: %s", raw)
		}
	}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "legacy"})
	raw := p.BuildRichCardWithTemplateData(core.CardStatusStopped, "", []core.ToolStep{step}, "answer", false, "", false, core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 1})
	if !strings.Contains(raw, "状态：未知") || strings.Contains(raw, "退出码") || strings.Contains(raw, "执行中") {
		t.Fatalf("legacy false terminal state: %s", raw)
	}
}

func TestRichToolFallbackPreservesFailureAndAnswer(t *testing.T) {
	steps := []core.ToolStep{
		{Kind: core.ToolStepKindTool, Name: "Bash", Summary: "early", Status: "failed", Done: true, Result: "ERROR-KEEP"},
		{Kind: core.ToolStepKindTool, Name: "Bash", Summary: "later", Status: "completed", Done: true},
	}
	opt := richCardOptions{metadata: core.CardTemplateData{Lang: core.LangChinese, ToolCalls: 2}, richDisplay: &core.RichToolDisplayConfig{Style: "compact", ToolMaxSteps: 1}}
	body := strings.Repeat("答", 8800)
	raw := richCardActivityFallback(body, core.CardStatusDone, steps, "", false, opt)
	if len(raw) > maxRichCardJSONBytes || !strings.Contains(raw, body) || !strings.Contains(raw, "执行过程 · 2 步") || !strings.Contains(raw, "ERROR-KEEP") || !strings.Contains(raw, "已隐藏 1 步") {
		t.Fatalf("fallback dropped answer or failure: bytes=%d", len(raw))
	}
	huge := strings.Repeat("答", 10000)
	raw = richCardActivityFallback(huge, core.CardStatusDone, steps, "", false, opt)
	if !strings.Contains(raw, huge) || strings.Contains(raw, "ERROR-KEEP") {
		t.Fatal("fallback must preserve oversized body without adding activity")
	}
}

func TestRichToolDisplayMissingTurnStartKeepsDuration(t *testing.T) {
	p := &Platform{}
	p.SetRichToolDisplay(core.RichToolDisplayConfig{Style: "compact"})
	started := time.Date(2026, 12, 4, 22, 25, 15, 0, time.UTC)
	step := core.ToolStep{Kind: core.ToolStepKindTool, Name: "Read", StartedAt: started, FinishedAt: started.Add(313 * time.Millisecond), Status: "completed", Done: true}
	for _, turnStartedAt := range []time.Time{{}, started.Add(time.Second)} {
		raw := p.BuildRichCardWithTemplateData(core.CardStatusDone, "", []core.ToolStep{step}, "answer", false, "", false, core.CardTemplateData{TurnStartedAt: turnStartedAt})
		if !strings.Contains(raw, "313ms · ") || strings.Contains(raw, "22:25:15") || strings.Contains(raw, "+0s") || strings.Contains(raw, " · 313ms") {
			t.Fatalf("missing or invalid turn start should only show duration: %s", raw)
		}
	}
}

func TestRichToolSemanticInputDoesNotReparseACPText(t *testing.T) {
	p := &Platform{}
	for _, tc := range []struct {
		name, input, summary, title string
		kind                        core.ToolInputKind
	}{
		{"shell", "cat <<'EOF'\nbody\nEOF", "cat <<'EOF'…", "Inspect files", core.ToolInputCommand},
		{"shell", `echo "=== check ==="`, `echo "=== check ==="`, "Run command", core.ToolInputCommand},
		{"shell", `GIT_TOKEN="fixture" git status`, "GIT_TOKEN=[redacted] git status", "Run command", core.ToolInputCommand},
		{"shell", "git status", "git status", "Run command", core.ToolInputDescription},
		{"delegate_task", "Review 'settings.yaml'", "Review 'settings.yaml'", "Run sub-agent", core.ToolInputDetail},
		{"task", "", "", "Run sub-agent", core.ToolInputDescription},
	} {
		summary, title, _ := p.PrepareRichToolSemanticInput(tc.name, tc.input, tc.kind, 100)
		if summary != tc.summary || title != tc.title {
			t.Errorf("%s: got %q (%s), want %q (%s)", tc.input, summary, title, tc.summary, tc.title)
		}
	}
}

func TestRichToolDisplayBrowserCodeNavigation(t *testing.T) {
	d := buildToolDisplay("playwright_browser_run_code", `{"code":"async (page) => { await page.goto('https://example.com/path?token=HIDE_ME#PRIVATE'); await page.fill('#x', 'NOT_FOR_CARD'); }"}`)
	if d.Title != "Browser" || !strings.Contains(d.Detail, "https://example.com/path") || strings.Contains(d.Detail, "HIDE_ME") || strings.Contains(d.Detail, "PRIVATE") || strings.Contains(d.Detail, "NOT_FOR_CARD") {
		t.Fatalf("unexpected browser detail: %+v", d)
	}
	d = buildToolDisplay("playwright_browser_run_code", `{"code":"sendPassword('NOT_FOR_CARD')"}`)
	if d.Detail != d.Title {
		t.Fatalf("script should not turn into visible detail: %+v", d)
	}
}
