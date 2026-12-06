package core

import "strings"

// toolTextEnd is the byte offset immediately before the last tool started.
// Do not guess from headings or a provider's final payload when it disagrees
// with the streamed prose.
func splitRichReplyProcess(streamed, complete string, toolTextEnd int) (process, final string, ok bool) {
	if toolTextEnd <= 0 || toolTextEnd >= len(streamed) || streamed != complete {
		return "", "", false
	}
	process, final = streamed[:toolTextEnd], streamed[toolTextEnd:]
	if strings.TrimSpace(process) == "" || strings.TrimSpace(final) == "" {
		return "", "", false
	}
	return process, final, true
}
