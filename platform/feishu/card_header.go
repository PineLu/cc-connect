package feishu

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/chenhg5/cc-connect/core"
)

const cardTagMaxRunes = 20

func (cfg *feishuCardTemplates) enabled() bool {
	return cfg != nil && (cfg.summary != nil || cfg.header != nil || cfg.tag != nil || cfg.avatar)
}

func renderCardTag(cfg *feishuCardTemplates, data cardTemplateData) string {
	if cfg == nil || cfg.tag == nil {
		return ""
	}
	var out strings.Builder
	if err := cfg.tag.Execute(&out, data); err != nil {
		slog.Warn("feishu: card tag template execution failed; hiding tag", "error", err)
		return ""
	}
	runes := []rune(normalizeCardTemplateText(out.String()))
	if len(runes) > cardTagMaxRunes {
		runes = runes[:cardTagMaxRunes]
	}
	return string(runes)
}

// Only decorate a pre-existing reply header; keep the existing status color.
func decorateReplyHeader(header map[string]any, cfg *feishuCardTemplates, data cardTemplateData, avatarKey string) {
	if header == nil || cfg == nil || (!cfg.avatar && cfg.tag == nil) {
		return
	}
	if cfg.avatar && avatarKey != "" {
		header["icon"] = map[string]any{"tag": "custom_icon", "img_key": avatarKey}
	} else {
		delete(header, "icon")
	}
	if tag := renderCardTag(cfg, data); tag != "" {
		header["text_tag_list"] = []map[string]any{{
			"tag": "text_tag", "text": map[string]any{"tag": "plain_text", "content": tag}, "color": "neutral",
		}}
	} else {
		delete(header, "text_tag_list")
	}
}

func decorateReplyHeaderJSON(raw string, cfg *feishuCardTemplates, data cardTemplateData, avatarKey string) string {
	if cfg == nil || (!cfg.avatar && cfg.tag == nil) {
		return raw
	}
	var card map[string]any
	if json.Unmarshal([]byte(raw), &card) != nil {
		return raw
	}
	header, _ := card["header"].(map[string]any)
	if header == nil {
		return raw
	}
	decorateReplyHeader(header, cfg, data, avatarKey)
	b, err := json.Marshal(card)
	if err != nil {
		return raw
	}
	return string(b)
}

// Retry only a structured, definitive field validation error, never a
// timeout or possibly-delivered response. Other cards are left untouched.
func (p *Platform) withoutRejectedHeaderDecoration(raw string, err error) (string, bool) {
	cfg := p.cardTemplates.Load()
	if cfg == nil || (!cfg.avatar && cfg.tag == nil) || err == nil || errors.Is(err, core.ErrMaybeDelivered) || isTransientError(err) {
		return raw, false
	}
	var msg string
	var cardErr *feishuCardAPIError
	var sendErr *feishuSendAPIError
	if errors.As(err, &cardErr) && cardErr.Code != 0 && cardErr.Code != 2200 && cardErr.Code != 230020 {
		msg = cardErr.Msg
	} else if errors.As(err, &sendErr) && sendErr.code != 0 && sendErr.code != 2200 && sendErr.code != 230020 &&
		sendErr.statusCode != http.StatusTooManyRequests && sendErr.statusCode < 500 {
		msg = sendErr.msg
	} else {
		return raw, false
	}
	msg = strings.ToLower(msg)
	if !strings.Contains(msg, "invalid") && !strings.Contains(msg, "not found") && !strings.Contains(msg, "not exist") &&
		!strings.Contains(msg, "unsupported") && !strings.Contains(msg, "not support") && !strings.Contains(msg, "expired") &&
		!strings.Contains(msg, "illegal") && !strings.Contains(msg, "limit") {
		return raw, false
	}
	var card map[string]any
	if json.Unmarshal([]byte(raw), &card) != nil {
		return raw, false
	}
	header, _ := card["header"].(map[string]any)
	if header == nil {
		return raw, false
	}
	changed := false
	if cfg.avatar && (strings.Contains(msg, "img_key") || strings.Contains(msg, "image_key") || strings.Contains(msg, "custom_icon")) {
		if icon, ok := header["icon"].(map[string]any); ok && icon["tag"] == "custom_icon" {
			if key, ok := icon["img_key"].(string); ok && key != "" {
				if state := p.avatar.current.Load(); state != nil &&
					(strings.Contains(msg, "img_key") || strings.Contains(msg, "image_key")) &&
					(strings.Contains(msg, "invalid") || strings.Contains(msg, "not found") ||
						strings.Contains(msg, "not exist") || strings.Contains(msg, "expired")) {
					state.invalidate(key)
				}
				delete(header, "icon")
				changed = true
			}
		}
	}
	if cfg.tag != nil && (strings.Contains(msg, "text_tag_list") || strings.Contains(msg, "text_tag")) {
		if _, ok := header["text_tag_list"]; ok {
			delete(header, "text_tag_list")
			changed = true
		}
	}
	if !changed {
		return raw, false
	}
	b, marshalErr := json.Marshal(card)
	if marshalErr != nil {
		return raw, false
	}
	slog.Warn("feishu: reply header decoration rejected; retrying without rejected field")
	return string(b), true
}
