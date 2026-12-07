package feishu

import (
	"encoding/json"
	"errors"
	"html"
	"regexp"
	"strings"
)

var (
	invalidCardMentionID = regexp.MustCompile(`(?i)\bErrorValue:\s*((?:ou|on|un)_[a-z0-9]+)\s*(?:;|$)`)
	cardMarkdownMention  = regexp.MustCompile(`(?is)<at\s+(?:id|user_id)\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))\s*>(.*?)</at>`)
)

// retryInvalidCardMention retries only explicit, attributable Feishu rejects.
// The retry still uses the caller's original card update or send operation.
func retryInvalidCardMention(raw string, err error, submit func(string) error) (string, error) {
	id := rejectedCardMentionID(err)
	if id == "" {
		return raw, err
	}
	if reduced, ok := downgradeCardMention(raw, id); ok {
		return reduced, submit(reduced)
	}
	return raw, err
}

func rejectedCardMentionID(err error) string {
	var cardErr *feishuCardAPIError
	var sendErr *feishuSendAPIError
	var code, subCode int
	var msg string
	switch {
	case errors.As(err, &cardErr):
		code, subCode, msg = cardErr.Code, cardErr.SubCode, cardErr.Msg
	case errors.As(err, &sendErr):
		code, msg = sendErr.code, sendErr.msg
		if match := feishuCardSubCodePattern.FindStringSubmatch(msg); len(match) == 2 && match[1] == "100290" {
			subCode = 100290
		}
	default:
		return ""
	}
	if code != 100290 && !(code == 230099 && subCode == 100290) {
		return ""
	}
	match := invalidCardMentionID.FindStringSubmatch(msg)
	if len(match) == 2 {
		return match[1]
	}
	return ""
}

// downgradeCardMention edits rendered Markdown only: card metadata, button
// values, other mentions, and literal examples in code are not changed.
func downgradeCardMention(raw, id string) (string, bool) {
	if !isCardJSON(raw) || !json.Valid([]byte(raw)) {
		return raw, false
	}
	var card map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&card) != nil {
		return raw, false
	}

	changed := false
	replace := func(markdown string) string {
		protected, code := protectMarkdownCodeRegions(markdown)
		protected = cardMarkdownMention.ReplaceAllStringFunc(protected, func(tag string) string {
			m := cardMarkdownMention.FindStringSubmatch(tag)
			if m[1] != id && m[2] != id && m[3] != id {
				return tag
			}
			changed = true
			label := strings.TrimSpace(html.UnescapeString(m[4]))
			if label == "" {
				// CardKit's canonical <at id=…></at> does not carry a name.
				return "（人员引用不可用）"
			}
			return strings.NewReplacer("\\", "\\\\", "<", "&lt;", ">", "&gt;",
				"|", "\\|", "[", "\\[", "]", "\\]", "*", "\\*", "`", "\\`").Replace(label)
		})
		return restoreMarkdownCodeRegions(protected, code)
	}

	var walk func(any)
	walk = func(node any) {
		switch value := node.(type) {
		case []any:
			for _, child := range value {
				walk(child)
			}
		case map[string]any:
			switch value["tag"] {
			case "markdown", "lark_md":
				if text, ok := value["content"].(string); ok {
					value["content"] = replace(text)
				}
			case "table":
				columns, _ := value["columns"].([]any)
				rows, _ := value["rows"].([]any)
				for _, col := range columns {
					column, _ := col.(map[string]any)
					name, _ := column["name"].(string)
					if name == "" || column["data_type"] != "markdown" {
						continue
					}
					for _, row := range rows {
						cells, _ := row.(map[string]any)
						if text, ok := cells[name].(string); ok {
							cells[name] = replace(text)
						}
					}
				}
			}
			for key, child := range value {
				switch key {
				case "elements", "columns", "fields", "items", "text", "header", "title":
					walk(child)
				}
			}
		}
	}
	walk(card["body"])
	walk(card["header"])
	if !changed {
		return raw, false
	}
	buf, err := json.Marshal(card)
	if err != nil {
		return raw, false
	}
	return string(buf), true
}
