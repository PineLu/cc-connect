package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/chenhg5/cc-connect/core"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const (
	maxRichCardElements       = 180
	richToolBudgetPercent     = 60
	richActivityBudgetPercent = 70
	// Reserve space for the complete header, footer and other fixed content.
	// This is a split threshold, not an independent allowance for activities.
	maxRichCardBodyBytes = 24000
)

type richCardCost struct {
	bytes, elements int
}

func (c richCardCost) add(other richCardCost) richCardCost {
	return richCardCost{c.bytes + other.bytes, c.elements + other.elements}
}

func (c richCardCost) fits(percent int) bool {
	return c.bytes <= maxRichCardJSONBytes*percent/100 && c.elements <= maxRichCardElements*percent/100
}

// Count tagged nodes recursively, including text/icon/header children. This is
// deliberately conservative, not a claim about the server's exact accounting.
func countRichCardElements(v any) int {
	switch node := v.(type) {
	case map[string]any:
		n := 0
		if _, ok := node["tag"].(string); ok {
			n++
		}
		for _, child := range node {
			n += countRichCardElements(child)
		}
		return n
	case []any:
		n := 0
		for _, child := range node {
			n += countRichCardElements(child)
		}
		return n
	default:
		return 0
	}
}

func decodeRichCard(raw []byte) (map[string]any, []any, bool) {
	var card map[string]any
	if json.Unmarshal(raw, &card) != nil || card["schema"] != "2.0" {
		return nil, nil, false
	}
	body, ok := card["body"].(map[string]any)
	if !ok {
		return nil, nil, false
	}
	elements, ok := body["elements"].([]any)
	return card, elements, ok
}

type richCardBudgetUsage struct {
	total, activity, tool richCardCost
}

func measureRichCard(raw []byte, hasToolPanel bool) (richCardBudgetUsage, bool) {
	card, elements, ok := decodeRichCard(raw)
	if !ok {
		return richCardBudgetUsage{}, false
	}
	usage := richCardBudgetUsage{total: richCardCost{len(raw), countRichCardElements(card)}}
	for _, elem := range elements {
		node, ok := elem.(map[string]any)
		if !ok || node["tag"] != "collapsible_panel" {
			continue
		}
		b, err := json.Marshal(node)
		if err != nil {
			return richCardBudgetUsage{}, false
		}
		cost := richCardCost{len(b), countRichCardElements(node)}
		usage.activity = usage.activity.add(cost)
		// buildRichCardJSONBytes always renders reasoning before tools.
		if hasToolPanel {
			usage.tool = cost
		}
	}
	return usage, true
}

func (u richCardBudgetUsage) fits() bool {
	return u.total.fits(100) && u.activity.fits(richActivityBudgetPercent) && u.tool.fits(richToolBudgetPercent)
}

func (u richCardBudgetUsage) bytesFit() bool {
	return u.total.bytes <= maxRichCardJSONBytes &&
		u.activity.bytes <= maxRichCardJSONBytes*richActivityBudgetPercent/100 &&
		u.tool.bytes <= maxRichCardJSONBytes*richToolBudgetPercent/100
}

func richCardFits(raw []byte, hasToolPanel bool) bool {
	usage, ok := measureRichCard(raw, hasToolPanel)
	return ok && usage.fits()
}

// richCardMarkdownParts preserves all source content, using the existing
// fence/table-aware splitter for overlong answers. JSON escaping, not rune
// count alone, determines the byte budget. The fast path preserves short
// answers and their formatting without modification.
func richCardMarkdownParts(md string) []string {
	size := func(s string) int {
		b, _ := json.Marshal(sanitizeCardMarkdownForCard(s))
		return len(b)
	}
	n := size(md)
	if n <= maxRichCardBodyBytes {
		return []string{md}
	}
	limit := min(maxRichCardBodyBytes, max(1000, maxRichCardBodyBytes*utf8.RuneCountInString(md)/max(n, 1)-100))
	for {
		parts := core.SplitMessageCodeFenceAware(md, limit)
		fits := true
		for _, part := range parts {
			if size(part) > maxRichCardBodyBytes {
				fits = false
				break
			}
		}
		if fits || limit <= 1000 {
			return parts
		}
		limit = max(1000, limit/2)
	}
}

// Only the rich-card main markdown carries this ID. Do not apply the activity
// fallback to arbitrary interactive cards (permissions, forms, progress, etc.).
func richCardMainText(elements []any) (map[string]any, bool) {
	for _, elem := range elements {
		node, ok := elem.(map[string]any)
		if ok && node["tag"] == "markdown" && node["element_id"] == richCardMainTextElementID {
			return node, true
		}
	}
	return nil, false
}

func richCardStreamFixedBytes(raw string) int {
	card, elements, ok := decodeRichCard([]byte(raw))
	if !ok {
		return 0
	}
	main, ok := richCardMainText(elements)
	if !ok {
		return 0
	}
	main["content"] = ""
	b, err := json.Marshal(card)
	if err != nil {
		return 0
	}
	return len(b) - 2 // JSON string quotes included in the next encoded content
}

func isRichCardCapacityRejection(code int, msg string) bool {
	return (code == 300305 || code == 230099) && strings.Contains(strings.ToLower(msg), "element exceeds the limit")
}

func richCardLocalCapacityError(raw string) error {
	card, elements, ok := decodeRichCard([]byte(raw))
	if !ok {
		return nil
	}
	if _, ok := richCardMainText(elements); !ok {
		return nil
	}
	if !(richCardCost{len(raw), countRichCardElements(card)}).fits(100) {
		return core.ErrCardCapacityExceeded
	}
	return nil
}

func richCardCapacityRejected(err error) bool {
	// Only retry explicit capacity rejection, never an ambiguous delivery.
	if errors.Is(err, core.ErrCardCapacityExceeded) {
		return true
	}
	var send *feishuSendAPIError
	if errors.As(err, &send) {
		return isRichCardCapacityRejection(send.code, send.msg)
	}
	return false
}

// Drop expensive activity components first, preserving the actual panel
// titles/counts, main text, header, summary, status and footer. The second
// variant removes even the count lines if the server still rejects the card.
func reducedRichCard(raw string, keepCounts bool) (string, bool) {
	card, elements, ok := decodeRichCard([]byte(raw))
	if !ok {
		return "", false
	}
	if _, ok := richCardMainText(elements); !ok {
		return "", false
	}
	out := make([]any, 0, len(elements))
	changed := false
	for _, elem := range elements {
		node, ok := elem.(map[string]any)
		if !ok || node["tag"] != "collapsible_panel" {
			out = append(out, elem)
			continue
		}
		changed = true
		if keepCounts {
			header, _ := node["header"].(map[string]any)
			title, _ := header["title"].(map[string]any)
			if text, _ := title["content"].(string); text != "" {
				out = append(out, richPlaceholderElement(text))
			}
		}
	}
	if !changed {
		return "", false
	}
	card["body"].(map[string]any)["elements"] = out
	b, err := json.Marshal(card)
	return string(b), err == nil
}

// Retry the same original card, not the already-reduced version, so each
// fallback is deterministic. The caller owns message identity and sequence.
func retryReducedRichCard(raw string, err error, update func(string) error) (string, error) {
	if richCardCapacityRejected(err) {
		if card, elements, ok := decodeRichCard([]byte(raw)); ok {
			if unfolded, changed := unfoldRichReplyProcess(elements); changed {
				card["body"].(map[string]any)["elements"] = unfolded
				if b, marshalErr := json.Marshal(card); marshalErr == nil {
					slog.Info("feishu: reply process unfolded before retry", "reason", "card_capacity")
					raw = string(b)
					err = update(raw)
					if err == nil {
						return raw, nil
					}
				}
			}
		}
	}
	for _, keepCounts := range []bool{true, false} {
		if !richCardCapacityRejected(err) {
			break
		}
		reduced, ok := reducedRichCard(raw, keepCounts)
		if !ok {
			break
		}
		err = update(reduced)
		if err == nil {
			return reduced, nil
		}
	}
	return raw, err
}

func richCardPlainText(raw string) (string, bool) {
	card, elements, ok := decodeRichCard([]byte(raw))
	if !ok {
		return "", false
	}
	if _, ok := richCardMainText(elements); !ok {
		return "", false
	}
	elements, _ = unfoldRichReplyProcess(elements)
	var lines []string
	header, _ := card["header"].(map[string]any)
	title, _ := header["title"].(map[string]any)
	if s, _ := title["content"].(string); s != "" {
		lines = append(lines, s)
	}
	for _, elem := range elements {
		node, _ := elem.(map[string]any)
		switch node["tag"] {
		case "collapsible_panel":
			h, _ := node["header"].(map[string]any)
			t, _ := h["title"].(map[string]any)
			if s, _ := t["content"].(string); s != "" {
				lines = append(lines, s)
			}
		case "markdown":
			if s, _ := node["content"].(string); s != "" {
				lines = append(lines, s)
			}
		case "div":
			t, _ := node["text"].(map[string]any)
			if s, _ := t["content"].(string); s != "" {
				lines = append(lines, s)
			}
		}
	}
	return strings.Join(lines, "\n\n"), true
}

func sendRichCardWithCapacityFallback(raw string, sendCard, sendText func(string) error) error {
	send := func(candidate string) error {
		if err := richCardLocalCapacityError(candidate); err != nil {
			return err
		}
		return sendCard(candidate)
	}
	err := send(raw)
	_, err = retryReducedRichCard(raw, err, send)
	if !richCardCapacityRejected(err) {
		return err
	}
	plain, ok := richCardPlainText(raw)
	if !ok {
		return err
	}
	for _, part := range core.SplitMessageCodeFenceAware(plain, 4000) {
		if e := sendText(part); e != nil {
			return e
		}
	}
	return nil
}

// SendCardCapacityFallback is called after the original message has already
// rejected the full and reduced updates. Do not send the same card again.
func (p *Platform) SendCardCapacityFallback(ctx context.Context, rctx any, card string) error {
	rc, ok := rctx.(replyContext)
	if !ok {
		return fmt.Errorf("%s: invalid reply context type %T", p.tag(), rctx)
	}
	plain, ok := richCardPlainText(card)
	if !ok {
		return core.ErrCardCapacityExceeded
	}
	for _, part := range core.SplitMessageCodeFenceAware(plain, 4000) {
		raw, err := json.Marshal(map[string]string{"text": part})
		if err != nil {
			return err
		}
		if p.shouldUseThreadOrReplyAPI(rc) {
			_, err = p.replyMessage(ctx, rc, larkim.MsgTypeText, string(raw))
		} else {
			err = p.createMessage(ctx, rc.chatID, rc.receiveIDType, larkim.MsgTypeText, string(raw), "send")
		}
		if err != nil {
			return err
		}
	}
	return nil
}
