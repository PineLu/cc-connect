package core

import "strings"

// richReplyProcess records visible prose as tool boundaries arrive. The
// final reply and history have a separate, authoritative text path.
type richReplyProcess struct {
	current strings.Builder
	process []string
	blocked string
}

func (r *richReplyProcess) appendText(text string) {
	if r.blocked == "" {
		r.current.WriteString(text)
	}
}

func (r *richReplyProcess) beforeTool() {
	if r.blocked != "" {
		return
	}
	text := r.current.String()
	if strings.TrimSpace(text) == "" {
		// Keep whitespace between tools without counting another segment.
		if n := len(r.process); n > 0 && text != "" {
			r.process[n-1] += text
			r.current.Reset()
		}
		return
	}
	r.process = append(r.process, text)
	r.current.Reset()
}

func (r *richReplyProcess) block(reason string) {
	if r.blocked == "" {
		r.blocked = reason
	}
	r.current.Reset()
	r.process = nil
}

func (r *richReplyProcess) finish(complete string) (process []string, final, reason string) {
	if r.blocked != "" {
		return nil, "", r.blocked
	}
	if len(r.process) == 0 {
		return nil, "", ""
	}
	final = strings.TrimRight(r.current.String(), "\n ")
	if strings.TrimSpace(final) == "" {
		return nil, "", "no_final_text"
	}

	// Validate against the authoritative *raw* reply without rediscovering
	// any boundaries, rewriting history, or comparing raw with rendered text.
	remaining := strings.TrimRight(complete, "\n ")
	for _, segment := range r.process {
		var ok bool
		remaining, ok = strings.CutPrefix(remaining, segment)
		if !ok {
			return nil, "", "final_text_mismatch"
		}
	}
	if remaining != final {
		return nil, "", "final_text_mismatch"
	}
	return r.process, final, ""
}
