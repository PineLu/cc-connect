package feishu

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

// ID identifies the prose panel for lossless server-capacity fallback. Other
// collapsibles are presentation-only and may be removed independently.
const richReplyProcessTextID = "cc_reply_process"

func (p *Platform) FoldRichReplyProcess(raw string, process []string, final string) string {
	if len(process) == 0 {
		return raw
	}
	keepOriginal := func(reason string) string {
		slog.Info(p.tag()+": reply process not folded", "reason", reason, "segments", len(process))
		return raw
	}
	card, elements, ok := decodeRichCard([]byte(raw))
	if !ok {
		return keepOriginal("unsupported_card")
	}
	main, ok := richCardMainText(elements)
	if !ok {
		return keepOriginal("missing_card_body")
	}
	for _, segment := range process {
		if strings.TrimSpace(segment) == "" || replyProcessCutsFence(segment) {
			return keepOriginal("unsafe_markdown_boundary")
		}
	}
	fragments := append(append(make([]string, 0, len(process)+1), process...), final)
	// The complete card already passed through ResolveRichCardMarkdown.
	// Apply the same pure mention conversion before sanitizing the segments.
	// Do not resolve remote images again; retain the original card if image
	// resolution or any context-sensitive Markdown would change the body.
	for i, segment := range fragments {
		fragments[i] = convertFeishuTextMentionsToCardMentions(segment)
	}
	rendered := sanitizeCardMarkdownSegmentsForCard(fragments)
	// Compare rendered with rendered only, as a lossless fallback guard.
	// The event collector has already decided where each segment belongs.
	if original, _ := main["content"].(string); original != strings.Join(rendered, "") {
		return keepOriginal("rendered_body_changed")
	}
	main["content"] = rendered[len(process)]
	title := fmt.Sprintf(p.localize(core.MsgCardReplyProcess, "Process output · %d segments"), len(process))
	children := make([]map[string]any, 0, len(process))
	for _, segment := range rendered[:len(process)] {
		children = append(children, map[string]any{"tag": "markdown", "content": segment})
	}
	// The panel provides spacing between the text blocks; do not insert any
	// presentation whitespace into the stored text needed by fallback.
	children[0]["element_id"] = richReplyProcessTextID
	panel := buildRichPanel(title, children)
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
	if err != nil {
		return keepOriginal("invalid_folded_card")
	}
	if !richCardFits(b, false) {
		return keepOriginal("card_budget")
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
		if len(children) == 0 {
			continue
		}
		first, _ := children[0].(map[string]any)
		final, finalOK := main["content"].(string)
		if first["element_id"] != richReplyProcessTextID || !finalOK {
			continue
		}
		var restored strings.Builder
		for _, child := range children {
			node, _ := child.(map[string]any)
			text, ok := node["content"].(string)
			if node["tag"] != "markdown" || !ok {
				return elements, false
			}
			restored.WriteString(text)
		}
		restored.WriteString(final)
		main["content"] = restored.String()
		out := make([]any, 0, len(elements)-1)
		out = append(out, elements[:i]...)
		return append(out, elements[i+1:]...), true
	}
	return elements, false
}
