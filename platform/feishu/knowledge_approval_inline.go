package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/chenhg5/cc-connect/core"
	"github.com/google/uuid"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func (p *Platform) SendCandidateAnchor(ctx context.Context, raw any, card string) (any, bool, error) {
	rc, ok := raw.(replyContext)
	if !ok || p.knowledgeApproval == nil || rc.requesterOpenID == "" || !p.shouldUseThreadOrReplyAPI(rc) {
		return nil, false, nil
	}
	res, err := p.replyMessage(ctx, rc, larkim.MsgTypeInteractive, card)
	if err != nil || res.messageID == "" {
		return nil, true, err
	}
	return &feishuPreviewHandle{messageID: res.messageID, chatID: rc.chatID}, true, nil
}

func (p *Platform) AttachInlineKnowledgeApproval(ctx context.Context, rawCtx, rawHandle any, base string, ids []string, startedAt time.Time) {
	s := p.knowledgeApproval
	rc, ok := rawCtx.(replyContext)
	h, hasHandle := rawHandle.(*feishuPreviewHandle)
	if s == nil || !ok || !hasHandle || h == nil || rc.requesterOpenID == "" || rc.chatID == "" || h.messageID == "" || h.chatID != rc.chatID {
		if s != nil {
			slog.Warn(p.tag() + ": inline knowledge approval skipped; original card anchor did not match")
		}
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if len(ids) == 0 || len(ids) > core.MaxKnowledgeCandidatesPerTurn {
		return
	}
	now := time.Now()
	batch := make([]knowledgeCandidate, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		c, err := s.inspect(ctx, id)
		if err != nil || c.Created.Before(startedAt.Add(-time.Second)) || c.Created.After(now.Add(5*time.Second)) || seen[c.KnowledgeID] {
			slog.Warn(p.tag() + ": inline knowledge batch skipped; at least one candidate did not pass inspection")
			return
		}
		seen[c.KnowledgeID] = true
		batch = append(batch, c)
	}
	a := &knowledgeApproval{nonce: uuid.NewString(), owner: rc.requesterOpenID, chat: rc.chatID, message: h.messageID, state: "pending", batch: batch, inlineHandle: h, baseCard: base}
	card := knowledgeInlineCard(a, "pending")
	if card == "" {
		// Do not authorize against a short preview when the original won't fit.
		if brief := knowledgeInlineCard(a, "preview_capacity"); brief != "" {
			if p.patchInlineSnapshot(ctx, h, brief) == nil {
				return
			}
		}
		slog.Debug(p.tag() + ": confirmed reply card left unchanged; inline approval would exceed its budget")
		return
	}
	a.patchMu.Lock()
	defer a.patchMu.Unlock()
	s.mu.Lock()
	if !s.register(a, now) {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if err := p.patchInlineSnapshot(ctx, h, card); err != nil {
		s.mu.Lock()
		if a.state == "pending" {
			a.state = "undelivered"
		}
		s.mu.Unlock()
		slog.Warn(p.tag() + ": original reply preserved; inline knowledge approval update not confirmed")
		return
	}
	slog.Info(p.tag() + ": inline knowledge approval attached to final card")
}

// Don't invoke the capacity/header fallback here: it may strip existing
// activity or header elements. An inline control must never change the answer.
func (p *Platform) patchInlineSnapshot(ctx context.Context, h *feishuPreviewHandle, card string) error {
	if err := richCardLocalCapacityError(card); err != nil {
		return err
	}
	h.mu.Lock()
	cardID := h.cardID
	h.mu.Unlock()
	if cardID != "" {
		return p.updateCardEntity(ctx, h, card)
	}
	return p.patchCardMessage(ctx, h.messageID, card)
}

func knowledgeInlineStatus(state string) string {
	switch state {
	case "pending":
		return "待确认"
	case "preview_capacity":
		return "原文超出卡片容量，请在原话题核对"
	case "writing":
		return "正在校验并写入"
	case "written":
		return "已写入"
	case "skipped":
		return "已跳过，未写入"
	case "expired":
		return "候选已过期，请重新生成"
	case "changed":
		return "批次校验未通过，未写入"
	case "rollback_failed":
		return "回滚不完整，请人工核对"
	default:
		return "未能确认成功，不会自动重试"
	}
}

func knowledgeInlineCard(a *knowledgeApproval, state string) string {
	card, elements, ok := decodeRichCard([]byte(a.baseCard))
	if !ok {
		return ""
	}
	// BuildRichCard appends HR + notation markdown(s) as the final footer.
	// Target that suffix; don't treat notation nested inside tool rows as footer.
	at := len(elements)
	for at > 0 {
		node, _ := elements[at-1].(map[string]any)
		if node["tag"] != "markdown" || node["text_size"] != "notation" {
			break
		}
		at--
	}
	if at < len(elements) && at > 0 {
		if node, _ := elements[at-1].(map[string]any); node["tag"] == "hr" {
			at--
		}
	}
	batch := a.members()
	title := fmt.Sprintf("知识候选 · %d 条", len(batch))
	if state != "pending" {
		title += " · " + knowledgeInlineStatus(state)
	}
	var brief, full strings.Builder
	for i, c := range batch {
		action := "拟新增"
		if c.Replace {
			action = "拟更新"
		}
		number := ""
		if len(batch) > 1 {
			number = fmt.Sprintf("%d. ", i+1)
		}
		if i > 0 {
			brief.WriteString("\n\n")
			full.WriteString("\n\n")
		}
		previewTitle, conclusion, usage := knowledgeCardPreview(c)
		fmt.Fprintf(&brief, "**%s%s** · %s\n%s", number, escapeKnowledgeMarkdown(previewTitle), action, escapeKnowledgeMarkdown(conclusion))
		if usage != "" {
			fmt.Fprintf(&brief, "\n%s", escapeKnowledgeMarkdown(usage))
		}
		fmt.Fprintf(&full, "**%s%s** · %s｜%s\n%s\n适用范围：%s", number, escapeKnowledgeMarkdown(c.Title), action, escapeKnowledgeMarkdown(c.Domain), escapeKnowledgeMarkdownMultiline(c.Summary), escapeKnowledgeMarkdown(c.Scope))
	}
	panel := buildRichPanel(title, []map[string]any{{"tag": "markdown", "content": brief.String()}})
	insert := []any{panel}
	if state == "pending" {
		button := func(label, style, action string) map[string]any {
			return map[string]any{"tag": "button", "text": plainText(label), "type": style, "size": "small", "width": "default", "behaviors": []any{
				map[string]any{"type": "callback", "value": map[string]any{"action": "kb-approval:" + action + ":" + a.nonce}},
			}}
		}
		buttonColumn := func(child any) map[string]any {
			return map[string]any{"tag": "column", "width": "auto", "elements": []any{child}}
		}
		buttons := map[string]any{"tag": "column_set", "flex_mode": "none", "horizontal_spacing": "8px", "columns": []any{
			buttonColumn(button(fmt.Sprintf("写入全部 %d 条", len(batch)), "primary", "write")), buttonColumn(button("不写入", "default", "skip")),
		}}
		insert = []any{map[string]any{"tag": "column_set", "flex_mode": "flow", "horizontal_spacing": "8px", "columns": []any{
			map[string]any{"tag": "column", "width": "weighted", "weight": 1, "vertical_align": "top", "elements": []any{panel}},
			map[string]any{"tag": "column", "width": "auto", "vertical_align": "top", "elements": []any{buttons}},
		}}}
	}
	if state != "preview_capacity" {
		insert = append(insert, buildRichPanel("查看原文", []map[string]any{{"tag": "markdown", "content": full.String()}}))
	}
	final := make([]any, 0, len(elements)+len(insert))
	final = append(final, elements[:at]...)
	final = append(final, insert...)
	final = append(final, elements[at:]...)
	card["body"].(map[string]any)["elements"] = final
	out, err := json.Marshal(card)
	if err != nil || !(richCardCost{bytes: len(out), elements: countRichCardElements(card)}).fits(100) {
		return ""
	}
	return string(out)
}

// AI previews are optional. A missing or invalid pair uses a literal source excerpt.
func knowledgeCardPreview(c knowledgeCandidate) (title, conclusion, usage string) {
	valid := func(text string, limit int) bool {
		return !strings.ContainsAny(text, "\n\r\t") && knowledgeField(text, limit)
	}
	if valid(c.PreviewTitle, 18) && valid(c.PreviewSummary, 40) {
		if valid(c.PreviewUsage, 40) {
			usage = c.PreviewUsage
		}
		return c.PreviewTitle, c.PreviewSummary, usage
	}
	title = knowledgePreviewExcerpt(c.Title, 18)
	source := strings.Join(strings.Fields(c.Summary), " ")
	for i, r := range source {
		if strings.ContainsRune("。！？；!?", r) {
			source = source[:i+len(string(r))]
			break
		}
	}
	return title, knowledgePreviewExcerpt(source, 40), ""
}

func knowledgePreviewExcerpt(s string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(s), " "))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit-1]) + "…"
}

func escapeKnowledgeMarkdownMultiline(value string) string {
	lines := strings.Split(value, "\n")
	for i, line := range lines {
		lines[i] = escapeKnowledgeMarkdown(line)
	}
	return strings.Join(lines, "\n")
}

var knowledgeMarkdownEscapes = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;",
	"\\", "\\\\", "*", "\\*", "_", "\\_", "`", "\\`", "[", "\\[", "]", "\\]", "~", "\\~",
)

func escapeKnowledgeMarkdown(value string) string {
	return knowledgeMarkdownEscapes.Replace(strings.Join(strings.Fields(value), " "))
}
