package feishu

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chenhg5/cc-connect/core"
)

var richToolTitleKeys = map[string]core.MsgKey{
	"Load skill":       core.MsgRichToolLoadSkill,
	"Read":             core.MsgRichToolRead,
	"Edit":             core.MsgRichToolEdit,
	"Search tools":     core.MsgRichToolSearchTools,
	"Search web":       core.MsgRichToolSearchWeb,
	"Fetch web page":   core.MsgRichToolFetchWeb,
	"Search text":      core.MsgRichToolSearchText,
	"Search files":     core.MsgRichToolSearchFiles,
	"Command I/O":      core.MsgRichToolCommandIO,
	"Run command":      core.MsgRichToolRunCommand,
	"Browser":          core.MsgRichToolBrowser,
	"Run sub-agent":    core.MsgRichToolSubAgent,
	"Run tools":        core.MsgRichToolRunTools,
	"Update plan":      core.MsgRichToolUpdatePlan,
	"Check":            core.MsgRichToolCheck,
	"Analyze":          core.MsgRichToolAnalyze,
	"MCP tool":         core.MsgRichToolMCP,
	"Permissions":      core.MsgRichToolPermissions,
	"Computer use":     core.MsgRichToolComputerUse,
	"Code interpreter": core.MsgRichToolCodeInterpreter,
	"Ask user":         core.MsgRichToolAskUser,
	"LSP":              core.MsgRichToolLSP,
	"Skill Read":       core.MsgRichToolSkillRead,
	"Git":              core.MsgRichToolGit,
	"GitHub":           core.MsgRichToolGitHub,
	"cc-connect":       core.MsgRichToolCCConnect,
	"Run tests":        core.MsgRichToolRunTests,
	"Build":            core.MsgRichToolBuild,
	"Inspect process":  core.MsgRichToolInspectProcess,
	"Inspect files":    core.MsgRichToolInspectFiles,
	"Network":          core.MsgRichToolNetwork,
	"File operation":   core.MsgRichToolFileOperation,
	"Wait":             core.MsgRichToolWait,
}

func (p *Platform) SetRichToolDisplay(cfg core.RichToolDisplayConfig) {
	if cfg.Style == "" {
		cfg.Style = "compact"
	}
	p.richToolDisplay.Store(&cfg)
}

func richToolText(localize core.Localizer, key core.MsgKey) string {
	if localize != nil {
		if text := localize(key); text != "" {
			return text
		}
	}
	return core.NewI18n(core.LangEnglish).T(key)
}

func localizedRichToolTitle(title string, localize core.Localizer) string {
	if key, ok := richToolTitleKeys[title]; ok {
		return richToolText(localize, key)
	}
	return title
}

func (p *Platform) PrepareRichToolInput(name, input string, maxLen int) (summary, title, icon string) {
	display := buildToolDisplayLocalized(name, input, func(key core.MsgKey) string { return p.localize(key, core.NewI18n(core.LangEnglish).T(key)) })
	summary = display.Detail
	if maxLen > 0 && utf8.RuneCountInString(summary) > maxLen {
		summary = string([]rune(summary)[:maxLen]) + "..."
	}
	return summary, display.Title, display.IconToken
}

// PrepareRichToolSemanticInput displays an adapter-normalized value without
// reparsing shell quotes, embedded JSON, or a human-readable ACP title.
func (p *Platform) PrepareRichToolSemanticInput(name, input string, kind core.ToolInputKind, maxLen int) (summary, title, icon string) {
	display := buildToolDisplayLocalized(name, "", nil)
	localize := func(key core.MsgKey) string { return p.localize(key, core.NewI18n(core.LangEnglish).T(key)) }
	summary = sanitizeGenericToolText(input)
	if kind == core.ToolInputCommand {
		if line, _, _ := strings.Cut(summary, "\n"); line != summary {
			summary = strings.TrimSpace(line) + "…"
		}
		if display.Title == "Run command" {
			if classified, classifiedIcon, ok := classifyCommandToolDetail(summary); ok {
				display.Title, display.IconToken = classified, classifiedIcon
			}
		}
	} else if kind == core.ToolInputDetail {
		if desc := resolveToolDescriptor(name); desc != nil {
			summary = sanitizeToolDetail(desc.Sanitizer, summary)
		}
		if display.Title == "Read" && isSkillPathValue(summary) {
			display.Title = "Skill Read"
		}
	}
	summary = truncateToolDetail(summary, localize)
	if maxLen > 0 && utf8.RuneCountInString(summary) > maxLen {
		summary = string([]rune(summary)[:maxLen]) + "..."
	}
	return summary, display.Title, display.IconToken
}

func richToolDisplayForStep(step core.ToolStep, localize core.Localizer) toolDisplay {
	if step.DisplayTitle != "" {
		return toolDisplay{Title: step.DisplayTitle, IconToken: step.DisplayIcon, Detail: step.Summary}
	}
	return buildToolDisplayLocalized(step.Name, step.Summary, localize)
}

func richToolOutcome(step core.ToolStep, streaming bool) string {
	// An explicit non-terminal status cannot be turned into success by a
	// provisional flag or exit code. On turn termination it becomes unknown.
	if step.Status == "pending" || step.Status == "in_progress" {
		if streaming {
			return "in_progress"
		}
		return "unknown"
	}
	if step.Status == "failed" || (step.Success != nil && !*step.Success) || (step.ExitCode != nil && *step.ExitCode != 0) {
		return "failed"
	}
	if step.Status == "completed" || (step.Success != nil && *step.Success) || (step.ExitCode != nil && *step.ExitCode == 0) {
		return "completed"
	}
	if !step.Done && streaming {
		return "in_progress"
	}
	return "unknown"
}

func richToolStatusText(status string, localize core.Localizer) string {
	keys := map[string]core.MsgKey{"ok": core.MsgRichToolOK, "failed": core.MsgRichToolFailed, "completed": core.MsgRichToolCompleted, "in_progress": core.MsgRichToolRunning, "pending": core.MsgRichToolPending, "unknown": core.MsgRichToolUnknown}
	if key, ok := keys[status]; ok {
		return richToolText(localize, key)
	}
	return status
}

func richToolDiv(content, color, icon string) map[string]any {
	t := map[string]any{"tag": "plain_text", "content": content, "text_size": "notation"}
	if color != "" {
		t["text_color"] = color
	}
	div := map[string]any{"tag": "div", "text": t}
	if icon != "" {
		div["icon"] = map[string]any{"tag": "standard_icon", "token": icon}
	}
	return div
}

func richToolElapsed(d time.Duration) string {
	if d < time.Second {
		return fmt.Sprintf("%.0fms", float64(d)/float64(time.Millisecond))
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return fmt.Sprintf("%dm%02ds", int(d/time.Minute), int(d/time.Second)%60)
}

func compactRichToolElements(step core.ToolStep, turnStartedAt time.Time, system, tool core.Localizer, streaming bool) []map[string]any {
	d := richToolDisplayForStep(step, system)
	title := localizedRichToolTitle(d.Title, tool)
	outcome := richToolOutcome(step, streaming)
	symbol, color := "?", "grey"
	switch outcome {
	case "completed":
		symbol, color = "✓", "green"
	case "failed":
		symbol, color = "✕", "red"
	case "in_progress":
		symbol, color = "…", "grey"
	}
	meta := []string{}
	if !turnStartedAt.IsZero() && !step.StartedAt.IsZero() && !step.StartedAt.Before(turnStartedAt) {
		seconds := int64(step.StartedAt.Sub(turnStartedAt) / time.Second)
		if seconds < 60 {
			meta = append(meta, fmt.Sprintf("+%ds", seconds))
		} else {
			meta = append(meta, fmt.Sprintf("+%dm%02ds", seconds/60, seconds%60))
		}
	}
	if !step.StartedAt.IsZero() && !step.FinishedAt.IsZero() && !step.FinishedAt.Before(step.StartedAt) {
		meta = append(meta, richToolElapsed(step.FinishedAt.Sub(step.StartedAt)))
	}
	cols := []map[string]any{{"tag": "column", "width": "weighted", "weight": 1, "vertical_align": "center", "elements": []map[string]any{richToolDiv(title, "", d.IconToken)}}}
	// Keep the original right alignment, but combine timing and outcome in
	// one component. All interpolated values here are generated by cc-connect.
	right := richToolDiv(symbol, color, "")
	if len(meta) > 0 {
		right = richToolDiv("", "", "")
		right["text"] = map[string]any{
			"tag": "lark_md", "text_size": "notation",
			"content": "<font color='grey'>" + strings.Join(meta, " · ") + " · </font><font color='" + color + "'>" + symbol + "</font>",
		}
	}
	cols = append(cols, map[string]any{"tag": "column", "width": "auto", "vertical_align": "center", "elements": []map[string]any{right}})
	elements := []map[string]any{{"tag": "column_set", "flex_mode": "none", "columns": cols}}
	if d.Detail != "" && d.Detail != d.Title {
		elements = append(elements, richToolDiv(d.Detail, "grey", ""))
	}
	if outcome == "failed" && strings.TrimSpace(step.Result) != "" {
		elements = append(elements, richToolDiv(sanitizeGenericToolText(step.Result), "red", ""))
	}
	return elements
}

func legacyRichToolElement(step core.ToolStep, system, tool core.Localizer, streaming bool) map[string]any {
	d := richToolDisplayForStep(step, system)
	title := localizedRichToolTitle(d.Title, tool)
	lines := []string{title}
	if d.Detail != "" && d.Detail != d.Title {
		lines = append(lines, d.Detail)
	}
	status := step.Status
	outcome := richToolOutcome(step, streaming)
	if outcome == "unknown" && !streaming {
		status = "unknown"
	} else if outcome == "failed" {
		status = "failed"
	} else if status == "" && step.Success != nil {
		if *step.Success {
			status = "ok"
		} else {
			status = "failed"
		}
	}
	var parts []string
	if status != "" {
		parts = append(parts, fmt.Sprintf(richToolText(system, core.MsgRichToolStatus), richToolStatusText(status, system)))
	}
	if step.ExitCode != nil && (outcome == "completed" || outcome == "failed") {
		parts = append(parts, fmt.Sprintf(richToolText(system, core.MsgRichToolExit), *step.ExitCode))
	}
	if len(parts) > 0 {
		lines = append(lines, strings.Join(parts, " | "))
	}
	if result := strings.TrimSpace(step.Result); result != "" {
		lines = append(lines, sanitizeGenericToolText(result))
	}
	return richToolDiv(strings.Join(lines, "\n"), "", d.IconToken)
}

func richDisplayLimit(n int) int {
	if n < 1 {
		return 10
	}
	if n > 50 {
		return 50
	}
	return n
}

// selectRichPanelSteps keeps the latest window, reserving one slot for the
// newest observed failure if it would otherwise be hidden. The source order
// is preserved; a pinned older failure displaces the oldest normal row.
func selectRichPanelSteps(steps []core.ToolStep, limit int) []core.ToolStep {
	if limit <= 0 {
		return nil
	}
	if len(steps) <= limit {
		return steps
	}
	start := len(steps) - limit
	failure := -1
	for i := len(steps) - 1; i >= 0; i-- {
		if steps[i].Kind != core.ToolStepKindThinking && richToolOutcome(steps[i], false) == "failed" {
			failure = i
			break
		}
	}
	if failure < 0 || failure >= start {
		return steps[start:]
	}
	selected := make([]core.ToolStep, 0, limit)
	selected = append(selected, steps[failure])
	return append(selected, steps[start+1:]...)
}

func richPanelDisplayElements(steps []core.ToolStep, total, limit int, emptyText string, compact bool, turnStartedAt time.Time, system, tool core.Localizer, streaming bool) []map[string]any {
	if len(steps) == 0 {
		if total > 0 {
			return []map[string]any{richPlaceholderElement(fmt.Sprintf(richToolText(system, core.MsgRichToolHidden), total))}
		}
		return []map[string]any{richPlaceholderElement(emptyText)}
	}
	steps = selectRichPanelSteps(steps, richDisplayLimit(limit))
	elements := make([]map[string]any, 0, len(steps)*2+1)
	if hidden := total - len(steps); hidden > 0 {
		elements = append(elements, richPlaceholderElement(fmt.Sprintf(richToolText(system, core.MsgRichToolHidden), hidden)))
	}
	for _, step := range steps {
		if step.Kind == core.ToolStepKindThinking {
			elements = append(elements, richStepElement(step))
		} else if compact {
			elements = append(elements, compactRichToolElements(step, turnStartedAt, system, tool, streaming)...)
		} else {
			elements = append(elements, legacyRichToolElement(step, system, tool, streaming))
		}
	}
	return elements
}
