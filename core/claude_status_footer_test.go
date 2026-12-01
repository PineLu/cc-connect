package core

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// newClaudeFooterEngine returns an Engine with all three footer-related flags
// turned on, suitable for invoking buildClaudeStatusLineFooter as a method.
func newClaudeFooterEngine() *Engine {
	e := &Engine{}
	e.SetReplyFooterEnabled(true)
	e.SetShowContextIndicator(true)
	e.SetShowWorkdirIndicator(true)
	return e
}

func TestFormatStatusTokenCount(t *testing.T) {
	cases := map[int]string{
		0:     "0",
		1:     "1",
		999:   "999",
		1000:  "1.0k",
		40800: "40.8k",
		-5:    "0",
	}
	for in, want := range cases {
		got := formatStatusTokenCount(in)
		if got != want {
			t.Errorf("formatStatusTokenCount(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildClaudeStatusLineFooter_NilUsage(t *testing.T) {
	session := &controllableAgentSession{
		model:   "claude-opus-4-7[1m]",
		workDir: "/tmp/ws",
	}
	e := newClaudeFooterEngine()
	if got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}); got != "" {
		t.Errorf("expected empty footer for nil usage, got %q", got)
	}
}

func TestBuildClaudeStatusLineFooter_NoCacheTokens(t *testing.T) {
	// Cache-less agents (ACP/Hermes, codex, gemini) populate ContextUsage
	// without prompt-cache tiers: the footer still renders, but the token
	// segment must be plain "in N" — never the cw/cr grouping.
	session := &controllableAgentSession{
		model:   "glm-5.3-flash",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:   1000,
			OutputTokens:  200,
			ContextWindow: 1_000_000,
			UsedTokens:    1000,
		},
	}
	e := newClaudeFooterEngine()
	got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{})
	if got == "" {
		t.Fatal("expected footer for cache-less agent, got empty")
	}
	lines := strings.Split(got, "\n")
	line1 := lines[0]
	for _, want := range []string{"glm-5.3-flash", "out 200", "in 1.0k"} {
		if !strings.Contains(line1, want) {
			t.Errorf("line1 %q missing %q", line1, want)
		}
	}
	if strings.Contains(line1, "cw ") || strings.Contains(line1, "cr ") {
		t.Errorf("cache-less footer must not render cw/cr: %q", line1)
	}
}

// TestBuildClaudeStatusLineFooter_CumulativeInputUsesContextSize covers the
// ACP/Hermes case: PromptResponse.usage reports inputTokens as a SESSION-
// CUMULATIVE total (Hermes feeds it from agent.session_prompt_tokens, which
// only ever increments), so a long agentic turn can report far more input than
// the context window can hold (observed: in 21.1M on a 1M window). The footer
// must render "in" from UsedTokens — the context size right now — and drop the
// equally-cumulative cw/cr tiers. ctx% is unaffected (it already uses UsedTokens).
func TestBuildClaudeStatusLineFooter_CumulativeInputUsesContextSize(t *testing.T) {
	session := &controllableAgentSession{
		model:   "glm-5.3-flash",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			// 21.1M cumulative input vs a 1M window — the exact symptom.
			InputTokens:              21_100_000,
			CumulativeInputTokens:    true,
			OutputTokens:             1200,
			CachedInputTokens:        19_800_000,
			CacheCreationInputTokens: 40_000,
			ContextWindow:            1_000_000,
			UsedTokens:               471_000,
		},
	}
	e := newClaudeFooterEngine()
	got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{})
	lines := strings.Split(got, "\n")
	line1 := lines[0]

	// "in" must show the honest context size, never the cumulative counter.
	if !strings.Contains(line1, "in 471.0k") {
		t.Errorf("line1 = %q, want in 471.0k (UsedTokens, not cumulative input)", line1)
	}
	if strings.Contains(line1, "21.1M") || strings.Contains(line1, "in 21100") {
		t.Errorf("line1 = %q must not leak the cumulative input total", line1)
	}
	// Cumulative cache tiers are a subset of that same running total: omit them.
	if strings.Contains(line1, "cw ") || strings.Contains(line1, "cr ") {
		t.Errorf("cumulative footer must not render cw/cr: %q", line1)
	}
	// Output is additive and genuine — keep it.
	if !strings.Contains(line1, "out 1.2k") {
		t.Errorf("line1 = %q, want out 1.2k", line1)
	}
	// ctx% unchanged: 471000/1000000 = 47%.
	if !strings.Contains(line1, "ctx 47%") {
		t.Errorf("line1 = %q, want ctx 47%%", line1)
	}
}

// TestBuildClaudeStatusLineFooter_CumulativeInputWithoutUsedTokensSkipsIn
// covers the degenerate cumulative case: the agent flagged its input counter
// as cumulative but never supplied a used-context figure. Rendering "in" from
// the cumulative total would be claiming a prompt bigger than the window, so
// the segment is omitted entirely. ctx% is omitted too — on this path every
// remaining counter (TotalTokens included) is itself cumulative, so occupancy
// is genuinely unknown until a usage_update arrives.
func TestBuildClaudeStatusLineFooter_CumulativeInputWithoutUsedTokensSkipsIn(t *testing.T) {
	session := &controllableAgentSession{
		model:   "glm-5.3-flash",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:           21_100_000,
			CumulativeInputTokens: true,
			OutputTokens:          800,
			TotalTokens:           21_100_800,
			ContextWindow:         1_000_000,
		},
	}
	e := newClaudeFooterEngine()
	got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{})
	line1 := strings.Split(got, "\n")[0]
	if strings.Contains(line1, "in ") {
		t.Errorf("line1 = %q, want no 'in' segment without an honest per-request figure", line1)
	}
	if strings.Contains(line1, "ctx ") {
		t.Errorf("line1 = %q, want no ctx segment when occupancy is unknown", line1)
	}
	if !strings.Contains(line1, "out 800") {
		t.Errorf("line1 = %q, want out 800 (additive output survives)", line1)
	}
}

// TestBuildClaudeStatusLineFooter_CumulativeInputSkipsCacheTierGrouping
// guards against regression in the Anthropic branch: when input is cumulative
// we must NOT fall into the "in X cw Y cr Z" grouping even though cache tiers
// are present (they are, after all, non-zero here).
func TestBuildClaudeStatusLineFooter_CumulativeInputSkipsCacheTierGrouping(t *testing.T) {
	session := &controllableAgentSession{
		model:   "glm-5.3-flash",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:              21_100_000,
			CumulativeInputTokens:    true,
			OutputTokens:             1200,
			CachedInputTokens:        19_800_000,
			CacheCreationInputTokens: 40_000,
			ContextWindow:            1_000_000,
			UsedTokens:               471_000,
		},
	}
	e := newClaudeFooterEngine()
	line1 := strings.Split(e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}), "\n")[0]
	for _, forbidden := range []string{"cw ", "cr ", "19.8M", "40.0k"} {
		if strings.Contains(line1, forbidden) {
			t.Errorf("line1 = %q, must not render cumulative cache tier %q", line1, forbidden)
		}
	}
}

// TestBuildClaudeStatusLineFooter_WindowOccupancyOnlyFallsThrough covers an
// agent that reports only window occupancy (UsedTokens/ContextWindow) but no
// per-turn input/output tokens and no cache tiers: it must fall through to the
// legacy single-line quota footer instead of rendering a token-less CCD line.
func TestBuildClaudeStatusLineFooter_WindowOccupancyOnlyFallsThrough(t *testing.T) {
	session := &controllableAgentSession{
		model:   "gpt-5.4",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			UsedTokens:    181424,
			ContextWindow: 258400,
		},
	}
	e := newClaudeFooterEngine()
	if got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}); got != "" {
		t.Errorf("window-only usage must fall through to legacy footer, got %q", got)
	}
}

func TestBuildClaudeStatusLineFooter_FullRender(t *testing.T) {
	session := &controllableAgentSession{
		model:   "claude-opus-4-7[1m]",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:              1,
			OutputTokens:             168,
			CacheCreationInputTokens: 971,
			CachedInputTokens:        40800,
			ContextWindow:            1_000_000,
			UsedTokens:               1 + 971 + 40800,
		},
	}
	e := newClaudeFooterEngine()
	got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{})
	// 41772 / 1_000_000 = 4.17% → rounds to 4%.
	// Output is two lines:
	//   line 1: <model id> · out N · in N cw N cr N · ctx N%
	//   line 2: <workspace dir>
	lines := strings.Split(got, "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines (metrics + dir), got %d: %q", len(lines), got)
	}
	parts := strings.Split(lines[0], " · ")
	if len(parts) != 4 {
		t.Fatalf("expected 4 segments on line 1, got %d: %q", len(parts), lines[0])
	}
	if parts[0] != "claude-opus-4-7[1m]" {
		t.Errorf("segment 0 = %q, want raw model id", parts[0])
	}
	if parts[1] != "out 168" {
		t.Errorf("out segment = %q, want %q", parts[1], "out 168")
	}
	if parts[2] != "in 1 cw 971 cr 40.8k" {
		t.Errorf("in/cw/cr segment = %q, want %q", parts[2], "in 1 cw 971 cr 40.8k")
	}
	if parts[3] != "ctx 4%" {
		t.Errorf("ctx segment = %q, want %q", parts[3], "ctx 4%")
	}
	if lines[1] == "" || !strings.Contains(lines[1], "ws") {
		t.Errorf("line 2 = %q, want workspace path containing 'ws'", lines[1])
	}
}

// TestBuildClaudeStatusLineFooter_FooterDisabled verifies that the master
// reply_footer toggle suppresses the footer outright.
func TestBuildClaudeStatusLineFooter_FooterDisabled(t *testing.T) {
	session := &controllableAgentSession{
		model:   "claude-opus-4-7[1m]",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:              1,
			OutputTokens:             168,
			CacheCreationInputTokens: 971,
			CachedInputTokens:        40800,
			ContextWindow:            1_000_000,
			UsedTokens:               1 + 971 + 40800,
		},
	}
	e := newClaudeFooterEngine()
	e.SetReplyFooterEnabled(false)
	if got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}); got != "" {
		t.Errorf("reply_footer=false must suppress footer, got %q", got)
	}
}

// TestBuildClaudeStatusLineFooter_HideContextLine hides line 1 (model/tokens/ctx)
// but keeps line 2 (workdir) — only the workspace path should appear.
func TestBuildClaudeStatusLineFooter_HideContextLine(t *testing.T) {
	session := &controllableAgentSession{
		model:   "claude-opus-4-7[1m]",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:              1,
			OutputTokens:             168,
			CacheCreationInputTokens: 971,
			CachedInputTokens:        40800,
			ContextWindow:            1_000_000,
			UsedTokens:               1 + 971 + 40800,
		},
	}
	e := newClaudeFooterEngine()
	e.SetShowContextIndicator(false)
	got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{})
	if strings.Contains(got, "\n") {
		t.Errorf("line 1 should be hidden — got multi-line footer: %q", got)
	}
	if got == "" || !strings.Contains(got, "ws") {
		t.Errorf("expected workdir-only footer containing 'ws', got %q", got)
	}
	if strings.Contains(got, "ctx ") || strings.Contains(got, "out ") {
		t.Errorf("metrics segments must not appear when show_context_indicator=false: %q", got)
	}
}

// TestBuildClaudeStatusLineFooter_HideWorkdirLine hides line 2 (workdir) but
// keeps line 1 (metrics) — no newline, no path.
func TestBuildClaudeStatusLineFooter_HideWorkdirLine(t *testing.T) {
	session := &controllableAgentSession{
		model:   "claude-opus-4-7[1m]",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:              1,
			OutputTokens:             168,
			CacheCreationInputTokens: 971,
			CachedInputTokens:        40800,
			ContextWindow:            1_000_000,
			UsedTokens:               1 + 971 + 40800,
		},
	}
	e := newClaudeFooterEngine()
	e.SetShowWorkdirIndicator(false)
	got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{})
	if strings.Contains(got, "\n") {
		t.Errorf("line 2 should be hidden — got multi-line footer: %q", got)
	}
	if !strings.Contains(got, "ctx ") {
		t.Errorf("metrics line missing ctx segment: %q", got)
	}
	if strings.Contains(got, "ws") {
		t.Errorf("workspace path must not appear when show_workdir_indicator=false: %q", got)
	}
}

// TestBuildClaudeStatusLineFooter_HideBothLines disables both per-line flags
// while keeping the master reply_footer on — footer collapses to empty.
func TestBuildClaudeStatusLineFooter_HideBothLines(t *testing.T) {
	session := &controllableAgentSession{
		model:   "claude-opus-4-7[1m]",
		workDir: "/tmp/ws",
		contextUsage: &ContextUsage{
			InputTokens:              1,
			OutputTokens:             168,
			CacheCreationInputTokens: 971,
			CachedInputTokens:        40800,
			ContextWindow:            1_000_000,
			UsedTokens:               1 + 971 + 40800,
		},
	}
	e := newClaudeFooterEngine()
	e.SetShowContextIndicator(false)
	e.SetShowWorkdirIndicator(false)
	if got := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}); got != "" {
		t.Errorf("both lines hidden should yield empty footer, got %q", got)
	}
}

func TestFooterTemplateToolCallsAndEffort(t *testing.T) {
	e := newLegacyFooterEngine()
	e.i18n = NewI18n(LangEnglish)
	e.SetFooterTemplate(`{{.Model}}{{if .Effort}} · effort:{{.Effort}}{{end}}{{if .ToolCalls}} · tools {{.ToolCalls}}{{end}}`)
	agent := &stubFooterAgent{model: "claude-test", effort: "high"}
	if got, want := e.buildReplyFooter(agent, nil, "", "", time.Time{}, 3), "claude-test · effort:high · tools 3"; got != want {
		t.Fatalf("template with tools and effort = %q, want %q", got, want)
	}
	if got, want := e.buildReplyFooter(agent, nil, "", "", time.Time{}, 0), "claude-test · effort:high"; got != want {
		t.Fatalf("zero tools must be omitted: %q, want %q", got, want)
	}

	session := &controllableAgentSession{
		model:        "hermes-model",
		contextUsage: &ContextUsage{ContextWindow: 200000, InputTokens: 200, OutputTokens: 100, UsedTokens: 1000},
	}
	if got := e.buildClaudeStatusLineFooter(nil, session, "", time.Time{}, 2); got != "hermes-model · tools 2" {
		t.Fatalf("CCD template missing tool count or added unsupported effort: %q", got)
	}
	if got := e.composeRichStatusFooter(false, time.Now(), nil, session, "", 2); !strings.Contains(got, "tools 2") {
		t.Fatalf("rich footer missing tool count: %q", got)
	}
	if got := e.composeRichStatusFooter(true, time.Now(), nil, session, "", 2); got != "" {
		t.Fatalf("streaming rich card must not show premature footer: %q", got)
	}
}

func TestStatusLineToolCallsZeroAndNonzero(t *testing.T) {
	e := newClaudeFooterEngine()
	session := &controllableAgentSession{
		model:        "hermes-model",
		contextUsage: &ContextUsage{ContextWindow: 100000, InputTokens: 200, OutputTokens: 100, UsedTokens: 5000},
	}
	positive := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}, 4)
	if !strings.Contains(positive, "ctx 5% · tools 4") {
		t.Fatalf("tool count must appear in status line, got %q", positive)
	}
	zero := e.buildClaudeStatusLineFooter(nil, session, "/tmp/ws", time.Time{}, 0)
	if strings.Contains(zero, "tools ") {
		t.Fatalf("zero tool count should be hidden, got %q", zero)
	}
}

func TestFooterToolCountLocalization(t *testing.T) {
	tests := []struct {
		lang Language
		want string
	}{
		{LangEnglish, "tools 2"},
		{LangChinese, "工具 2"},
		{LangTraditionalChinese, "工具 2"},
		{LangJapanese, "ツール 2"},
		{LangSpanish, "herramientas 2"},
	}
	for _, tc := range tests {
		t.Run(string(tc.lang), func(t *testing.T) {
			e := newClaudeFooterEngine()
			e.ctx = context.Background()
			e.i18n = NewI18n(tc.lang)
			e.SetShowWorkdirIndicator(false)
			agent := &stubFooterAgent{model: "test-model"}
			session := &controllableAgentSession{
				model: "test-model",
				contextUsage: &ContextUsage{
					ContextWindow: 100000,
					InputTokens:   100,
					OutputTokens:  50,
					UsedTokens:    500,
				},
			}

			for name, got := range map[string]string{
				"legacy": e.buildReplyFooter(agent, nil, "", "", time.Time{}, 2),
				"status": e.buildClaudeStatusLineFooter(agent, session, "", time.Time{}, 2),
				"rich":   e.composeRichStatusFooter(false, time.Now(), agent, session, "", 2),
			} {
				if !strings.Contains(got, tc.want) {
					t.Errorf("%s footer %q missing localized %q", name, got, tc.want)
				}
				if strings.Count(got, tc.want) != 1 {
					t.Errorf("%s footer %q should have exactly one count segment", name, got)
				}
			}

			e.SetFooterTemplate("{{.Model}}{{if .ToolCallsText}} · {{.ToolCallsText}}{{end}}")
			if got := e.buildClaudeStatusLineFooter(agent, session, "", time.Time{}, 2); got != "test-model · "+tc.want {
				t.Fatalf("localized template = %q", got)
			}
			if got := e.buildClaudeStatusLineFooter(agent, session, "", time.Time{}, 0); got != "test-model" {
				t.Fatalf("zero tools should not display localized label: %q", got)
			}
		})
	}
}

// ── buildReplyFooter (legacy single-line) toggle matrix ───────────────────────

// stubFooterAgent is a minimal Agent that exposes GetModel/GetReasoningEffort/
// GetWorkDir but never reports usage — so buildReplyFooter renders only
// model · effort · contextLeft · cwd segments deterministically.
type stubFooterAgent struct {
	stubAgent
	model   string
	effort  string
	workDir string
}

func (a *stubFooterAgent) GetModel() string           { return a.model }
func (a *stubFooterAgent) GetReasoningEffort() string { return a.effort }
func (a *stubFooterAgent) GetWorkDir() string         { return a.workDir }

// newLegacyFooterEngine returns an Engine with all three footer flags on,
// suitable for invoking buildReplyFooter directly against the legacy single-
// line footer path.
func newLegacyFooterEngine() *Engine {
	e := &Engine{}
	e.SetReplyFooterEnabled(true)
	e.SetShowContextIndicator(true)
	e.SetShowWorkdirIndicator(true)
	return e
}

func TestBuildReplyFooter_LegacyAllSegments(t *testing.T) {
	e := newLegacyFooterEngine()
	e.i18n = NewI18n(LangEnglish)
	agent := &stubFooterAgent{model: "gpt-5.4", effort: "xhigh", workDir: "/tmp/ws"}
	got := e.buildReplyFooter(agent, nil, "/tmp/ws", "100% left", time.Time{})
	wantSubs := []string{"gpt-5.4", "xhigh", "100% left", "ws"}
	for _, sub := range wantSubs {
		if !strings.Contains(got, sub) {
			t.Errorf("legacy footer = %q, missing %q", got, sub)
		}
	}
	// Segments joined by " · ".
	if !strings.Contains(got, " · ") {
		t.Errorf("legacy footer = %q, expected ' · ' separators", got)
	}
}

func TestBuildReplyFooter_NoUsageShowsUnknownContext(t *testing.T) {
	e := newLegacyFooterEngine()
	e.ctx = context.Background()
	e.i18n = NewI18n(LangEnglish)
	agent := &stubFooterAgent{model: "claude-test", workDir: "/tmp/ws"}
	got := e.buildReplyFooter(agent, nil, "/tmp/ws", "", time.Time{})
	for _, segment := range []string{"claude-test", "ctx: ?", "ws"} {
		if !strings.Contains(got, segment) {
			t.Errorf("footer with missing usage = %q, missing %q", got, segment)
		}
	}
}

func TestComposeRichStatusFooter_NoUsageShowsUnknownContext(t *testing.T) {
	e := newClaudeFooterEngine()
	e.i18n = NewI18n(LangEnglish)
	agent := &stubFooterAgent{model: "claude-test", workDir: "/tmp/ws"}
	got := e.composeRichStatusFooter(false, time.Now(), agent, nil, "/tmp/ws")
	for _, segment := range []string{"claude-test", "ctx: ?", "ws"} {
		if !strings.Contains(got, segment) {
			t.Errorf("rich footer with missing usage = %q, missing %q", got, segment)
		}
	}
}

func TestCompactReplyFooterPath_HomeRelativeDeepPathStaysFull(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	shortPath := filepath.Join(homeDir, "codes", "cc-connect")
	if got, want := compactReplyFooterPath(shortPath), "~/codes/cc-connect"; got != want {
		t.Fatalf("short home path = %q, want %q", got, want)
	}

	deepPath := filepath.Join(homeDir, "code", "TechStudio", "projects", "core", "agents", "ceo")
	if got, want := compactReplyFooterPath(deepPath), "~/code/TechStudio/projects/core/agents/ceo"; got != want {
		t.Fatalf("deep home path = %q, want %q", got, want)
	}
}

func TestBuildReplyFooter_LegacyHidesContextSegments(t *testing.T) {
	e := newLegacyFooterEngine()
	e.SetShowContextIndicator(false)
	e.i18n = NewI18n(LangEnglish)
	agent := &stubFooterAgent{model: "gpt-5.4", effort: "xhigh", workDir: "/tmp/ws"}
	// With model/effort/contextLeft all suppressed, only cwd would remain —
	// and a workdir-only footer is suppressed entirely (regression #701).
	if got := e.buildReplyFooter(agent, nil, "/tmp/ws", "100% left", time.Time{}); got != "" {
		t.Errorf("legacy footer with show_context_indicator=false = %q, want empty (workdir-only suppressed)", got)
	}
}

func TestBuildReplyFooter_LegacyHidesWorkdirSegment(t *testing.T) {
	e := newLegacyFooterEngine()
	e.SetShowWorkdirIndicator(false)
	e.i18n = NewI18n(LangEnglish)
	agent := &stubFooterAgent{model: "gpt-5.4", effort: "xhigh", workDir: "/tmp/ws"}
	got := e.buildReplyFooter(agent, nil, "/tmp/ws", "100% left", time.Time{})
	if got == "" {
		t.Fatalf("legacy footer should still render line-1 segments")
	}
	if strings.Contains(got, "ws") {
		t.Errorf("legacy footer with show_workdir_indicator=false = %q, must not contain workdir", got)
	}
	for _, sub := range []string{"gpt-5.4", "xhigh", "100% left"} {
		if !strings.Contains(got, sub) {
			t.Errorf("legacy footer = %q, missing %q (line-1 must remain)", got, sub)
		}
	}
}

func TestBuildReplyFooter_LegacyMasterToggleOff(t *testing.T) {
	e := newLegacyFooterEngine()
	e.SetReplyFooterEnabled(false)
	e.i18n = NewI18n(LangEnglish)
	agent := &stubFooterAgent{model: "gpt-5.4", effort: "xhigh", workDir: "/tmp/ws"}
	if got := e.buildReplyFooter(agent, nil, "/tmp/ws", "100% left", time.Time{}); got != "" {
		t.Errorf("reply_footer=false must short-circuit, got %q", got)
	}
}

// ── sendChunksWithStatusFooter helper ─────────────────────────────────────────

// stubFooterSendingPlatform implements StatusFooterSender, capturing every
// call so tests can verify the routing decision (footer-aware vs plain Send).
type stubFooterSendingPlatform struct {
	stubPlatformEngine
	footerCalls []string // "<content>|FOOTER|<footer>"
	failFooter  bool     // when true, SendWithStatusFooter returns an error
	maybeSent   bool     // when true, SendWithStatusFooter returns ErrMaybeDelivered
}

type stubFinalReplyLimitPlatform struct {
	stubPlatformEngine
	maxRunes int
}

func (p *stubFinalReplyLimitPlatform) MaxFinalReplyRunes() int { return p.maxRunes }

type stubFinalReplyTableSplitPlatform struct {
	stubFinalReplyLimitPlatform
	splitCalls int
	maxTables  int
}

func (p *stubFinalReplyTableSplitPlatform) SplitMarkdownByTables(md string) []string {
	p.splitCalls++
	p.maxTables = 5
	return strings.Split(md, "\n--CARD-SPLIT--\n")
}

func (p *stubFooterSendingPlatform) SendWithStatusFooter(_ context.Context, _ any, content, footer string) error {
	p.footerCalls = append(p.footerCalls, content+"|FOOTER|"+footer)
	if p.maybeSent {
		return fmt.Errorf("simulated ambiguous delivery: %w", ErrMaybeDelivered)
	}
	if p.failFooter {
		return fmt.Errorf("simulated SendWithStatusFooter failure")
	}
	return nil
}

func TestSendChunksWithStatusFooter_RoutesToFooterSender(t *testing.T) {
	p := &stubFooterSendingPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}}
	send := func(pl Platform, rctx any, content string) error {
		return pl.Send(context.Background(), rctx, content)
	}
	ok := sendChunksWithStatusFooter(context.Background(), p, "ctx", "hello body", "model · ctx 5%", send)
	if !ok {
		t.Fatal("expected success")
	}
	if len(p.footerCalls) != 1 {
		t.Fatalf("expected 1 SendWithStatusFooter call, got %d", len(p.footerCalls))
	}
	if !strings.Contains(p.footerCalls[0], "hello body") || !strings.Contains(p.footerCalls[0], "model · ctx 5%") {
		t.Errorf("footer call payload = %q, missing body or footer", p.footerCalls[0])
	}
	// Plain Send must NOT be called when footer routing succeeds.
	if got := p.getSent(); len(got) != 0 {
		t.Errorf("plain Send fallthrough = %#v, want empty when footer routing succeeded", got)
	}
}

func TestSendChunksWithStatusFooter_FallsBackInlineWhenFooterSenderFails(t *testing.T) {
	p := &stubFooterSendingPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}, failFooter: true}
	send := func(pl Platform, rctx any, content string) error {
		return pl.Send(context.Background(), rctx, content)
	}
	ok := sendChunksWithStatusFooter(context.Background(), p, "ctx", "hello body", "model · ctx 5%", send)
	if !ok {
		t.Fatal("expected success after fallback")
	}
	if len(p.footerCalls) != 1 {
		t.Fatalf("expected 1 attempted footer call, got %d", len(p.footerCalls))
	}
	sent := p.getSent()
	if len(sent) != 1 {
		t.Fatalf("expected 1 inline-fallback Send, got %#v", sent)
	}
	// Inline fallback applies appendReplyFooter using the upstream core footer shape.
	if !strings.Contains(sent[0], "hello body") || !strings.Contains(sent[0], "*model · ctx 5%*") {
		t.Errorf("inline fallback content = %q, missing body or footer", sent[0])
	}
}

func TestSendChunksWithStatusFooter_DoesNotDuplicateOnMaybeDelivered(t *testing.T) {
	// When SendWithStatusFooter reports a failure that may have delivered (e.g.
	// Feishu code=2200), re-sending the same chunk inline would duplicate the
	// message in the chat. The helper must bail instead of falling back.
	p := &stubFooterSendingPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}, maybeSent: true}
	send := func(pl Platform, rctx any, content string) error {
		return pl.Send(context.Background(), rctx, content)
	}
	ok := sendChunksWithStatusFooter(context.Background(), p, "ctx", "hello body", "model · ctx 5%", send)
	if ok {
		t.Fatal("expected false when footer send may have delivered")
	}
	if len(p.footerCalls) != 1 {
		t.Fatalf("expected 1 attempted footer call, got %d", len(p.footerCalls))
	}
	if sent := p.getSent(); len(sent) != 0 {
		t.Fatalf("expected no inline re-send on maybe-delivered error, got %#v", sent)
	}
}

func TestSendChunksWithStatusFooter_NoFooter(t *testing.T) {
	p := &stubFooterSendingPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}}
	send := func(pl Platform, rctx any, content string) error {
		return pl.Send(context.Background(), rctx, content)
	}
	ok := sendChunksWithStatusFooter(context.Background(), p, "ctx", "hello body", "", send)
	if !ok {
		t.Fatal("expected success")
	}
	// No footer → routes via plain Send only, never tries SendWithStatusFooter.
	if len(p.footerCalls) != 0 {
		t.Errorf("expected 0 footer calls when statusFooter empty, got %d", len(p.footerCalls))
	}
	if got := p.getSent(); len(got) != 1 || got[0] != "hello body" {
		t.Errorf("plain Send sequence = %#v, want one chunk verbatim", got)
	}
}

func TestSendChunksWithStatusFooter_UsesPlatformFinalReplyLimit(t *testing.T) {
	p := &stubFinalReplyLimitPlatform{
		stubPlatformEngine: stubPlatformEngine{n: "test"},
		maxRunes:           6000,
	}
	body := strings.Repeat("中", 5500)
	send := func(pl Platform, rctx any, content string) error {
		return pl.Send(context.Background(), rctx, content)
	}

	if ok := sendChunksWithStatusFooter(context.Background(), p, "ctx", body, "", send); !ok {
		t.Fatal("expected final reply send to succeed")
	}
	sent := p.getSent()
	if len(sent) != 1 || sent[0] != body {
		t.Fatalf("5500-rune body should stay in one chunk at platform limit 6000; sends=%d", len(sent))
	}
}

func TestFinalReplyMaxRunes_DefaultAndInvalidOverride(t *testing.T) {
	if got := finalReplyMaxRunes(&stubPlatformEngine{n: "test"}); got != maxPlatformMessageLen {
		t.Fatalf("default final reply limit = %d, want %d", got, maxPlatformMessageLen)
	}
	p := &stubFinalReplyLimitPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}, maxRunes: 0}
	if got := finalReplyMaxRunes(p); got != maxPlatformMessageLen {
		t.Fatalf("non-positive override must fall back to default; got %d", got)
	}
}

func TestSplitFinalReplyWithPlan_ReservesInlineFooterOnlyWhenNeeded(t *testing.T) {
	p := &stubFinalReplyLimitPlatform{stubPlatformEngine: stubPlatformEngine{n: "test"}, maxRunes: 100}
	footer := "model · ctx"

	shortChunks, shortLimit := splitFinalReplyWithPlan(p, strings.Repeat("x", 50), footer)
	if shortLimit != 100 || len(shortChunks) != 1 {
		t.Fatalf("short body should keep full platform budget; limit=%d chunks=%d", shortLimit, len(shortChunks))
	}

	chunks, splitLimit := splitFinalReplyWithPlan(p, strings.Repeat("x", 95), footer)
	if splitLimit >= 100 {
		t.Fatalf("near-limit body should reserve footer overhead; splitLimit=%d", splitLimit)
	}
	if len(chunks) < 2 {
		t.Fatalf("near-limit body should be re-split once footer is reserved; chunks=%d", len(chunks))
	}
	last := appendReplyFooter(chunks[len(chunks)-1], footer)
	if got := len([]rune(last)); got > 100 {
		t.Fatalf("last chunk + inline footer exceeds platform budget: %d > 100", got)
	}
}

func TestSplitFinalReplyWithPlan_AppliesPlatformTableChunking(t *testing.T) {
	p := &stubFinalReplyTableSplitPlatform{
		stubFinalReplyLimitPlatform: stubFinalReplyLimitPlatform{
			stubPlatformEngine: stubPlatformEngine{n: "test"},
			maxRunes:           6000,
		},
	}
	body := "**part one**\n--CARD-SPLIT--\n**part two**"

	chunks, splitLimit := splitFinalReplyWithPlan(p, body, "")
	if splitLimit != 6000 {
		t.Fatalf("split limit = %d, want 6000", splitLimit)
	}
	if p.splitCalls != 1 || p.maxTables != 5 {
		t.Fatalf("platform table splitter calls=%d maxTables=%d, want 1/5", p.splitCalls, p.maxTables)
	}
	if len(chunks) != 2 || chunks[0] != "**part one**" || chunks[1] != "**part two**" {
		t.Fatalf("platform table chunks = %#v", chunks)
	}
}

func TestFinalReplySplitVersion_BumpedForPlatformTableChunking(t *testing.T) {
	if finalReplySplitVersion != 2 {
		t.Fatalf("finalReplySplitVersion = %d, want 2", finalReplySplitVersion)
	}
}

func TestSendChunksWithStatusFooter_PlatformWithoutFooterSender(t *testing.T) {
	// stubPlatformEngine does NOT implement StatusFooterSender → must fall
	// through to inline appendReplyFooter on the last chunk.
	p := &stubPlatformEngine{n: "test"}
	send := func(pl Platform, rctx any, content string) error {
		return pl.Send(context.Background(), rctx, content)
	}
	ok := sendChunksWithStatusFooter(context.Background(), p, "ctx", "hello body", "model · ctx 5%", send)
	if !ok {
		t.Fatal("expected success")
	}
	sent := p.getSent()
	if len(sent) != 1 {
		t.Fatalf("expected 1 send, got %#v", sent)
	}
	if !strings.Contains(sent[0], "*model · ctx 5%*") {
		t.Errorf("expected wrapped footer inline, got %q", sent[0])
	}
}

func TestAppendReplyFooter_UsesUpstreamWrappedFooterShape(t *testing.T) {
	got := appendReplyFooter("hello world", "line1 metrics\n~/path/to/ws")
	wantSubs := []string{
		"hello world",
		"\n\n*line1 metrics\n~/path/to/ws*",
	}
	for _, sub := range wantSubs {
		if !strings.Contains(got, sub) {
			t.Errorf("appendReplyFooter result missing %q\nfull: %q", sub, got)
		}
	}
	// Single-line footer keeps the platform-agnostic wrapped shape.
	got = appendReplyFooter("body", "single")
	if got != "body\n\n*single*" {
		t.Errorf("single-line append = %q, want %q", got, "body\n\n*single*")
	}
	// Empty footer is a no-op.
	if got := appendReplyFooter("body", ""); got != "body" {
		t.Errorf("empty footer should be no-op, got %q", got)
	}
}
