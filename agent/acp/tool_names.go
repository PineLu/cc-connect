package acp

import (
	"encoding/json"
	"regexp"
	"strings"
)

const toolNameCacheMaxEntries = 1000

type toolCallKey struct {
	sessionID  string
	toolCallID string
}

// ACP v1 kind describes the operation category, whereas title is arbitrary
// human-readable text (and may change while a call is running).
var acpToolIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,63}$`)

func acpToolKindName(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "execute", "bash", "shell", "terminal":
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

// ACP title is a display fallback, never an unbounded tool name.
func acpToolDisplayInput(toolName, title string, raw json.RawMessage) string {
	var params map[string]any
	if json.Unmarshal(raw, &params) == nil {
		for _, key := range []string{"command", "cmd", "script"} {
			if command, ok := params[key].(string); ok && strings.TrimSpace(command) != "" {
				// Put the executable action first so a short display limit
				// does not show only a comment instead of the command.
				if desc, ok := params["description"].(string); ok && strings.TrimSpace(desc) != "" {
					return command + "\n# " + desc
				}
				return command
			}
		}
		for _, key := range []string{"file_path", "path"} {
			if path, ok := params[key].(string); ok && strings.TrimSpace(path) != "" {
				return path
			}
		}
	}
	var plain string
	if json.Unmarshal(raw, &plain) == nil && strings.TrimSpace(plain) != "" {
		return plain
	}
	title = strings.TrimSpace(title)
	if title != "" && !strings.EqualFold(title, toolName) {
		alias := acpToolName("", title)
		kindAlias := acpToolKindName(title)
		if (alias == "tool" || !strings.EqualFold(alias, toolName)) && !strings.EqualFold(kindAlias, toolName) {
			return title
		}
	}
	return summarizeACPToolInput(toolName, raw)
}

// resolveToolCallName keeps a stable normalized category across partial updates.
// A later explicit kind can refine a call initially missing its category.
func (s *acpSession) resolveToolCallName(params json.RawMessage) string {
	var wrap struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Type       string `json:"sessionUpdate"`
			ToolCallID string `json:"toolCallId"`
			Title      string `json:"title"`
			Kind       string `json:"kind"`
			Status     string `json:"status"`
		} `json:"update"`
	}
	if json.Unmarshal(params, &wrap) != nil {
		return ""
	}
	u := wrap.Update
	if (u.Type != "tool_call" && u.Type != "tool_call_update") || u.ToolCallID == "" {
		return ""
	}
	if wrap.SessionID == "" {
		wrap.SessionID = s.currentACPSessionID()
	}
	key := toolCallKey{wrap.SessionID, u.ToolCallID}
	s.toolNameMu.Lock()
	defer s.toolNameMu.Unlock()
	name := acpToolKindName(u.Kind)
	if name == "" {
		name = s.toolNameByID[key]
	}
	if name == "" || name == "tool" {
		if u.Title != "" || u.Kind != "" {
			name = acpToolName(u.Kind, u.Title)
		}
	}
	status := strings.ToLower(strings.TrimSpace(u.Status))
	if status == "completed" || status == "failed" {
		delete(s.toolNameByID, key)
	} else if name != "" {
		if s.toolNameByID == nil {
			s.toolNameByID = make(map[toolCallKey]string)
		}
		// Bound incomplete calls too, in case the agent never sends a terminal update.
		if _, exists := s.toolNameByID[key]; !exists && len(s.toolNameByID) >= toolNameCacheMaxEntries {
			for k := range s.toolNameByID {
				delete(s.toolNameByID, k)
				if len(s.toolNameByID) <= toolNameCacheMaxEntries/2 {
					break
				}
			}
		}
		s.toolNameByID[key] = name
	}
	return name
}
