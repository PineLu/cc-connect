package feishu

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

// ID identifies the prose panel for lossless server-capacity fallback. Other
// collapsibles are presentation-only and may be removed independently.
const richReplyProcessTextID = "cc_reply_process"

func (p *Platform) FoldRichReplyProcess(raw, process, final string, processSegments int) string {
	card, elements, ok := decodeRichCard([]byte(raw))
	if !ok || processSegments < 1 || replyProcessCutsFence(process) {
		return raw
	}
	main, ok := richCardMainText(elements)
	if !ok {
		return raw
	}
	rendered := sanitizeCardMarkdownSegmentsForCard([]string{process, final})
	// The existing card can already have a different body (e.g. resolved
	// attachments). Never change it if independent rendering changes any text.
	if original, _ := main["content"].(string); original != rendered[0]+rendered[1] {
		return raw
	}
	main["content"] = rendered[1]
	title := fmt.Sprintf(p.localize(core.MsgCardReplyProcess, "Process output · %d segments"), processSegments)
	panel := buildRichPanel(title, []map[string]any{
		{"tag": "markdown", "element_id": richReplyProcessTextID, "content": rendered[0]},
	})
	out := make([]any, 0, len(elements)+1)
	// Reasoning and tools are already directly before the main text. Keep
	// all three activity panels together without moving the answer or footer.
	for _, elem := range elements {
		if node, ok := elem.(map[string]any); ok && node["element_id"] == richCardMainTextElementID {
			out = append(out, panel)
		}
		out = append(out, elem)
	}
	card["body"].(map[string]any)["elements"] = out
	b, err := json.Marshal(card)
	if err != nil || !richCardFits(b, false) {
		return raw
	}
	return string(b)
}

// Do not put the second half of a fenced code block into another component.
func replyProcessCutsFence(prefix string) bool {
	var marker byte
	var size int
	for _, line := range strings.Split(prefix, "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) > 3 || len(trimmed) < 3 || (trimmed[0] != '`' && trimmed[0] != '~') {
			continue
		}
		i := 1
		for i < len(trimmed) && trimmed[i] == trimmed[0] {
			i++
		}
		if marker == 0 && i >= 3 {
			marker, size = trimmed[0], i
		} else if trimmed[0] == marker && i >= size && strings.TrimSpace(trimmed[i:]) == "" {
			marker, size = 0, 0
		}
	}
	return marker != 0
}

// Unfold before the ordinary activity-panel downgrade or plain-text fallback.
func unfoldRichReplyProcess(elements []any) ([]any, bool) {
	main, ok := richCardMainText(elements)
	if !ok {
		return elements, false
	}
	for i, elem := range elements {
		panel, _ := elem.(map[string]any)
		if panel["tag"] != "collapsible_panel" {
			continue
		}
		children, _ := panel["elements"].([]any)
		if len(children) != 1 {
			continue
		}
		child, _ := children[0].(map[string]any)
		process, processOK := child["content"].(string)
		final, finalOK := main["content"].(string)
		if child["element_id"] != richReplyProcessTextID || !processOK || !finalOK {
			continue
		}
		main["content"] = process + final
		out := make([]any, 0, len(elements)-1)
		out = append(out, elements[:i]...)
		return append(out, elements[i+1:]...), true
	}
	return elements, false
}
