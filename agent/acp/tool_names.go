package acp

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

const (
	toolCallCacheMaxEntries    = 1000
	toolCallCacheMaxInputBytes = 16 * 1024 // larger inputs are rendered only on arrival
)

type acpToolCallDisplay struct {
	name     string
	rawInput json.RawMessage
}

type toolCallKey struct {
	sessionID  string
	toolCallID string
}

// ACP v1 kind describes the operation category, whereas title is arbitrary
// human-readable text (and may change while a call is running).
var acpToolIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,63}$`)

func acpToolKindName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "execute", "bash", "shell", "terminal", "exec", "exec_command", "run_shell_command":
		return "shell"
	case "read", "edit", "delete", "move", "think", "fetch", "switch_mode":
		return strings.ToLower(strings.TrimSpace(kind))
	case "write":
		return "write"
	case "search":
		// ACP search may be local or remote; do not classify it as web search.
		return "lookup"
	default:
		return ""
	}
}

func acpToolName(kind, title string) string {
	if name := acpToolKindName(kind); name != "" {
		return name
	}
	title = strings.TrimSpace(title)
	switch strings.ToLower(title) {
	case "run command", "execute command":
		return "shell"
	case "read file":
		return "read"
	}
	if acpToolIdentifier.MatchString(title) {
		return title
	}
	return "tool"
}

// The protocol category remains authoritative for known operations. For
// "other", use the programmatic name rather than guessing from the title.
func acpReportedToolName(kind, name, title string) string {
	if canonical := acpToolKindName(kind); canonical != "" {
		return canonical
	}
	if name = strings.TrimSpace(name); acpToolIdentifier.MatchString(name) {
		if canonical := acpToolKindName(name); canonical != "" {
			return canonical
		}
		return name
	}
	return acpToolName(kind, title)
}

func acpToolDisplayInput(toolName, title string, raw json.RawMessage) (string, core.ToolInputKind) {
	toolName = strings.ToLower(toolName)
	var fields []string
	inputKind := core.ToolInputDetail
	switch toolName {
	case "shell", "bash", "execute", "terminal", "exec", "exec_command", "run_shell_command":
		fields, inputKind = []string{"command", "cmd", "script"}, core.ToolInputCommand
	case "read", "read_file", "write", "write_file", "edit", "edit_file", "delete", "move":
		fields = []string{"file_path", "path", "filePath"}
	case "task", "agent", "delegate", "delegate_task", "spawn", "spawn_agent", "wait_agent", "close_agent", "send_input", "resume_agent":
		fields = []string{"title", "description", "task", "prompt"}
	case "search", "lookup":
		fields = []string{"query", "pattern"}
	case "fetch":
		fields = []string{"url"}
	}
	if len(fields) > 0 {
		var params map[string]json.RawMessage
		if json.Unmarshal(raw, &params) == nil {
			if value := acpFirstString(params, fields); value != "" {
				return value, inputKind
			}
			// Common one-level wrappers only. Do not search arbitrary objects
			// for text or render unknown raw inputs into a group chat.
			for _, key := range []string{"input", "arguments", "params"} {
				var nested map[string]json.RawMessage
				if json.Unmarshal(params[key], &nested) == nil {
					if value := acpFirstString(nested, fields); value != "" {
						return value, inputKind
					}
				}
			}
		}
		var plain string
		if json.Unmarshal(raw, &plain) == nil && strings.TrimSpace(plain) != "" {
			return strings.TrimSpace(plain), inputKind
		}
	}
	title = strings.TrimSpace(title)
	if title != "" && !strings.EqualFold(title, toolName) {
		alias := acpToolName("", title)
		if (alias == "tool" || !strings.EqualFold(alias, toolName)) && !strings.EqualFold(acpToolKindName(title), toolName) {
			return title, core.ToolInputDescription
		}
	}
	return "", core.ToolInputDescription
}

func acpFirstString(params map[string]json.RawMessage, keys []string) string {
	for _, key := range keys {
		var value string
		if json.Unmarshal(params[key], &value) == nil && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

// resolveToolCallDisplay keeps the display inputs for partial updates scoped
// by both session and call. Omitted/null input leaves the prior value intact.
func (s *acpSession) resolveToolCallDisplay(params json.RawMessage) acpToolCallDisplay {
	var wrap struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Type       string          `json:"sessionUpdate"`
			ToolCallID string          `json:"toolCallId"`
			Title      string          `json:"title"`
			Name       string          `json:"name"`
			Kind       string          `json:"kind"`
			Status     string          `json:"status"`
			RawInput   json.RawMessage `json:"rawInput"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &wrap) != nil {
		return acpToolCallDisplay{}
	}
	u := wrap.Update
	if (u.Type != "tool_call" && u.Type != "tool_call_update") || u.ToolCallID == "" {
		return acpToolCallDisplay{}
	}
	if wrap.SessionID == "" {
		wrap.SessionID = s.currentACPSessionID()
	}
	key := toolCallKey{wrap.SessionID, u.ToolCallID}
	s.toolDisplayMu.Lock()
	defer s.toolDisplayMu.Unlock()
	call := s.toolDisplayByID[key]
	if canonical := acpToolKindName(u.Kind); canonical != "" {
		call.name = canonical
	} else if acpToolIdentifier.MatchString(strings.TrimSpace(u.Name)) && acpToolKindName(call.name) == "" {
		call.name = acpReportedToolName(u.Kind, u.Name, u.Title)
	} else if (call.name == "" || call.name == "tool") && (u.Title != "" || u.Kind != "") {
		call.name = acpToolName(u.Kind, u.Title)
	}
	if len(u.RawInput) > 0 && string(u.RawInput) != "null" {
		call.rawInput = u.RawInput
	}
	status := strings.ToLower(strings.TrimSpace(u.Status))
	if status == "completed" || status == "failed" {
		delete(s.toolDisplayByID, key)
		return call
	}
	if call.name == "" && len(call.rawInput) == 0 {
		return call
	}
	if s.toolDisplayByID == nil {
		s.toolDisplayByID = make(map[toolCallKey]acpToolCallDisplay)
	}
	if _, exists := s.toolDisplayByID[key]; !exists && len(s.toolDisplayByID) >= toolCallCacheMaxEntries {
		for k := range s.toolDisplayByID {
			delete(s.toolDisplayByID, k)
			if len(s.toolDisplayByID) <= toolCallCacheMaxEntries/2 {
				break
			}
		}
	}
	cached := call
	if len(cached.rawInput) > toolCallCacheMaxInputBytes {
		cached.rawInput = nil
	}
	s.toolDisplayByID[key] = cached
	return call
}
