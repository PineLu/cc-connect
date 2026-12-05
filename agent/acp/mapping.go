package acp

import (
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

// mapSessionUpdate turns one ACP session/update payload into zero or more core events.
func mapSessionUpdate(sessionID string, params json.RawMessage, toolName string, cachedInput ...json.RawMessage) []core.Event {
	var wrap struct {
		SessionID string          `json:"sessionId"`
		Update    json.RawMessage `json:"update"`
	}
	if err := json.Unmarshal(params, &wrap); err != nil || len(wrap.Update) == 0 {
		slog.Debug("acp: mapSessionUpdate: failed to parse wrap", "error", err, "params_bytes", len(params))
		return nil
	}
	sid := wrap.SessionID
	if sid == "" {
		sid = sessionID
	}

	var head struct {
		SessionUpdate string `json:"sessionUpdate"`
	}
	if err := json.Unmarshal(wrap.Update, &head); err != nil {
		slog.Debug("acp: mapSessionUpdate: failed to parse head", "error", err, "update_bytes", len(wrap.Update))
		return nil
	}

	switch head.SessionUpdate {
	case "agent_message_chunk":
		return mapAgentMessageChunk(sid, wrap.Update)
	case "tool_call":
		return mapToolCall(sid, wrap.Update, toolName, cachedInput...)
	case "tool_call_update":
		return mapToolCallUpdate(sid, wrap.Update, toolName, cachedInput...)
	case "plan":
		return mapPlan(sid, wrap.Update)
	case "user_message_chunk":
		// History replay during session/load — suppress to avoid echoing user input.
		return nil
	case "usage_update":
		// Context token accounting; cached on the session for
		// GetContextUsage (see maybeAbsorbUsageUpdate), never rendered.
		return nil
	default:
		// Optional vendor / future ACP shapes — best-effort text extraction.
		return mapSessionUpdateFallback(sid, head.SessionUpdate, wrap.Update)
	}
}

// mapAgentMessageChunk handles agent_message_chunk and user_message_chunk updates.
// It supports multiple JSON formats for broader vendor compatibility:
// - Standard ACP: {"content": {"type": "text", "text": "..."}}
// - Alternative: {"content": {"text": "..."}} (type omitted)
// - Alternative: {"text": "..."} (top-level text field)
// - Alternative: {"content": "..."} (content as string)
func mapAgentMessageChunk(sessionID string, update json.RawMessage) []core.Event {
	// Try standard ACP format first
	var u struct {
		Content struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(update, &u); err == nil && u.Content.Text != "" {
		return []core.Event{{
			Type:      core.EventText,
			Content:   u.Content.Text,
			SessionID: sessionID,
		}}
	}

	// Try alternative format: content.text without type field
	var alt1 struct {
		Content struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(update, &alt1); err == nil && alt1.Content.Text != "" {
		return []core.Event{{
			Type:      core.EventText,
			Content:   alt1.Content.Text,
			SessionID: sessionID,
		}}
	}

	// Try alternative format: top-level text field
	var alt2 struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(update, &alt2); err == nil && alt2.Text != "" {
		return []core.Event{{
			Type:      core.EventText,
			Content:   alt2.Text,
			SessionID: sessionID,
		}}
	}

	// Try alternative format: content as string
	var alt3 struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(update, &alt3); err == nil && alt3.Content != "" {
		return []core.Event{{
			Type:      core.EventText,
			Content:   alt3.Content,
			SessionID: sessionID,
		}}
	}

	// Log unknown format for debugging
	slog.Debug("acp: mapAgentMessageChunk: unknown format", "update_bytes", len(update))
	return nil
}

func mapToolCall(sessionID string, update json.RawMessage, toolName string, cachedInput ...json.RawMessage) []core.Event {
	var u struct {
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title"`
		Name       string          `json:"name"`
		Kind       string          `json:"kind"`
		Status     string          `json:"status"`
		RawInput   json.RawMessage `json:"rawInput"`
	}
	if err := json.Unmarshal(update, &u); err != nil {
		return nil
	}
	if toolName == "" {
		toolName = acpReportedToolName(u.Kind, u.Name, u.Title)
	}
	rawInput := u.RawInput
	if (len(rawInput) == 0 || string(rawInput) == "null") && len(cachedInput) > 0 {
		rawInput = cachedInput[0]
	}
	input, inputKind := acpToolDisplayInput(toolName, u.Title, rawInput)
	return []core.Event{{
		Type:          core.EventToolUse,
		ToolName:      toolName,
		ToolInput:     input,
		ToolInputKind: inputKind,
		ToolCallID:    u.ToolCallID,
		ToolStatus:    strings.ToLower(strings.TrimSpace(u.Status)),
		SessionID:     sessionID,
	}}
}

func mapToolCallUpdate(sessionID string, update json.RawMessage, toolName string, cachedInput ...json.RawMessage) []core.Event {
	var u struct {
		ToolCallID string          `json:"toolCallId"`
		Title      string          `json:"title"`
		Name       string          `json:"name"`
		Kind       string          `json:"kind"`
		Status     string          `json:"status"`
		RawInput   json.RawMessage `json:"rawInput"`
		RawOutput  json.RawMessage `json:"rawOutput"`
		Content    []struct {
			Type    string `json:"type"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"content"`
	}
	if err := json.Unmarshal(update, &u); err != nil {
		return nil
	}
	body := extractToolCallContentText(u.Content)
	status := strings.ToLower(strings.TrimSpace(u.Status))
	if body == "" && status == "failed" {
		body = "(failed)"
	}
	if toolName == "" {
		toolName = acpReportedToolName(u.Kind, u.Name, u.Title)
	}
	rawInput := u.RawInput
	// A display metadata update may resolve an input we already saw.
	// Status/output-only frames need not run input extraction again.
	if (u.Title != "" || u.Kind != "" || u.Name != "") &&
		(len(rawInput) == 0 || string(rawInput) == "null") && len(cachedInput) > 0 {
		rawInput = cachedInput[0]
	}
	input, inputKind := acpToolDisplayInput(toolName, u.Title, rawInput)
	// Partial updates can change title/input or status without output.
	// Keep these for ID-based rich-card updates; they are not new calls.
	if body == "" && input == "" && status == "" && u.Kind == "" && u.Title == "" && u.Name == "" {
		return nil
	}
	if u.ToolCallID == "" && body == "" {
		return nil
	}
	event := core.Event{
		Type:          core.EventToolResult,
		ToolName:      toolName,
		ToolInput:     input,
		ToolInputKind: inputKind,
		ToolCallID:    u.ToolCallID,
		ToolStatus:    status,
		Content:       truncateRunes(body, 800),
		SessionID:     sessionID,
	}
	normalizeACPCommandResult(&event, u.RawOutput)
	return []core.Event{event}
}

// normalizeACPCommandResult handles the ACP text rawOutput envelope observed
// on shell calls (including CodeBuddy). Its completed lifecycle status can
// accompany a nonzero exit code or a still-running background command.
// Interpret only terminal shell results and the envelope's final metadata,
// never arbitrary output text, input, or other tools' file contents.
func normalizeACPCommandResult(event *core.Event, raw json.RawMessage) {
	if acpToolKindName(event.ToolName) != "shell" ||
		(event.ToolStatus != "completed" && event.ToolStatus != "failed") {
		return
	}
	var output struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &output) != nil || output.Type != "text" {
		// Other ACP result shapes retain their protocol status.
		return
	}
	event.ToolFinished = true
	text := strings.TrimSpace(strings.ReplaceAll(output.Text, "\r\n", "\n"))
	code, signaled, ok := acpCommandExitMetadata(text)
	if !ok {
		// No trustworthy command exit metadata in this envelope: the call
		// ended, but a background command may still be running.
		if event.ToolStatus == "completed" {
			event.ToolStatus = "unknown"
		} else if text != "" {
			event.Content = truncateRunes(text, 800)
		}
		return
	}
	success := event.ToolStatus != "failed" && code == 0 && !signaled
	event.ToolExitCode, event.ToolSuccess = &code, &success
	if !success {
		event.ToolStatus = "failed"
		// Keep the exit code visible even with a very short result limit.
		event.Content = truncateRunes("Exit Code: "+strconv.Itoa(code)+"\n"+text, 800)
	}
}

// acpCommandExitMetadata recognizes the observed stdout/stderr envelope with
// an anchored two-line exit-code/signal footer. Do not scan stdout for tokens
// such as "error" or "exit code"; those can be arbitrary command output.
func acpCommandExitMetadata(text string) (code int, signaled, ok bool) {
	if !strings.HasPrefix(text, "Stdout: ") || !strings.Contains(text, "\nStderr: ") {
		return 0, false, false
	}
	lines := strings.Split(text, "\n")
	if len(lines) < 4 {
		return 0, false, false
	}
	exitLine, signalLine := lines[len(lines)-2], lines[len(lines)-1]
	if !strings.HasPrefix(exitLine, "Exit Code: ") || !strings.HasPrefix(signalLine, "Signal: ") {
		return 0, false, false
	}
	code, err := strconv.Atoi(strings.TrimPrefix(exitLine, "Exit Code: "))
	signal := strings.TrimPrefix(signalLine, "Signal: ")
	if err != nil || signal == "" {
		return 0, false, false
	}
	return code, signal != "(none)", true
}

func extractToolCallContentText(blocks []struct {
	Type    string `json:"type"`
	Content struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}) string {
	var b strings.Builder
	for _, c := range blocks {
		if c.Content.Text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(c.Content.Text)
		}
	}
	return b.String()
}

// mapSessionUpdateFallback handles unknown sessionUpdate values (vendor extensions
// that still carry human-readable text). Never guesses auth or tool semantics.
func mapSessionUpdateFallback(sessionID string, kind string, update json.RawMessage) []core.Event {
	// Some agents may send reasoning as a dedicated discriminator; map to EventThinking.
	// NOTE: Hermes emits "agent_thought_chunk" (thought, not "thinking"); both spellings
	// must be recognized or the thought text falls through to the generic-text fallback
	// and gets delivered to IM as a normal answer — bypassing the thinking_messages switch.
	switch strings.ToLower(kind) {
	case "reasoning", "reasoning_chunk", "thinking", "agent_thinking_chunk", "agent_thought_chunk", "thought", "thought_chunk":
		var u struct {
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			Text string `json:"text"`
		}
		if json.Unmarshal(update, &u) != nil {
			return nil
		}
		t := u.Content.Text
		if t == "" {
			t = u.Text
		}
		if t == "" {
			return nil
		}
		return []core.Event{{
			Type:      core.EventThinking,
			Content:   t,
			SessionID: sessionID,
		}}
	case "message", "message_chunk", "text", "response":
		// Common vendor extensions for text output
		var u struct {
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
			Text    string `json:"text"`
			Message string `json:"message"`
		}
		if json.Unmarshal(update, &u) != nil {
			return nil
		}
		t := u.Content.Text
		if t == "" {
			t = u.Text
		}
		if t == "" {
			t = u.Message
		}
		if t == "" {
			return nil
		}
		return []core.Event{{
			Type:      core.EventText,
			Content:   t,
			SessionID: sessionID,
		}}
	default:
		// Last resort: try to extract any text-like field from the JSON
		var generic struct {
			Content struct {
				Text string `json:"text"`
			} `json:"content"`
			Text    string `json:"text"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(update, &generic); err != nil {
			return nil
		}
		t := generic.Content.Text
		if t == "" {
			t = generic.Text
		}
		if t == "" {
			t = generic.Message
		}
		if t != "" {
			slog.Debug("acp: mapSessionUpdateFallback: extracted text from unknown format", "kind", kind, "text_len", len(t))
			return []core.Event{{
				Type:      core.EventText,
				Content:   t,
				SessionID: sessionID,
			}}
		}
	}
	slog.Debug("acp: mapSessionUpdateFallback: unrecognized format", "kind", kind, "update_bytes", len(update))
	return nil
}

func mapPlan(sessionID string, update json.RawMessage) []core.Event {
	var u struct {
		Entries []struct {
			Content  string `json:"content"`
			Priority string `json:"priority"`
			Status   string `json:"status"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(update, &u); err != nil || len(u.Entries) == 0 {
		return nil
	}
	var b strings.Builder
	for i, e := range u.Entries {
		if i > 0 {
			b.WriteByte('\n')
		}
		line := e.Content
		if e.Status != "" {
			line = "[" + e.Status + "] " + line
		}
		b.WriteString(line)
	}
	return []core.Event{{
		Type:      core.EventThinking,
		Content:   b.String(),
		SessionID: sessionID,
	}}
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "..."
}

// permissionOption matches ACP session/request_permission option entries.
type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

func pickPermissionOptionID(allow bool, options []permissionOption) string {
	if len(options) == 0 {
		return ""
	}
	if allow {
		for _, o := range options {
			if strings.Contains(strings.ToLower(o.Kind), "allow") {
				return o.OptionID
			}
		}
		for _, o := range options {
			if strings.Contains(strings.ToLower(o.Name), "allow") {
				return o.OptionID
			}
		}
		return options[0].OptionID
	}
	for _, o := range options {
		if strings.Contains(strings.ToLower(o.Kind), "reject") || strings.Contains(strings.ToLower(o.Kind), "deny") {
			return o.OptionID
		}
	}
	for _, o := range options {
		if strings.Contains(strings.ToLower(o.Name), "reject") || strings.Contains(strings.ToLower(o.Name), "deny") {
			return o.OptionID
		}
	}
	return options[len(options)-1].OptionID
}

func buildPermissionResult(allow bool, optionID string) map[string]any {
	if !allow {
		if optionID == "" {
			return map[string]any{
				"outcome": map[string]any{"outcome": "cancelled"},
			}
		}
		return map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": optionID,
			},
		}
	}
	return map[string]any{
		"outcome": map[string]any{
			"outcome":  "selected",
			"optionId": optionID,
		},
	}
}
