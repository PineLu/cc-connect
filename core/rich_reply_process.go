package core

import "strings"

// toolTextEnd is the byte offset before the last tool started. processEnds
// holds the ends of non-empty text runs, in the same order they arrived.
// Do not guess from headings or from a conflicting provider result.
func splitRichReplyProcess(streamed, complete string, toolTextEnd int, processEnds []int) (process []string, final string, ok bool) {
	// Final replies already trim trailing newlines and spaces. Ignore only
	// that difference; keep the final body and all interior bytes intact.
	if toolTextEnd <= 0 || toolTextEnd >= len(complete) ||
		strings.TrimRight(streamed, "\n ") != strings.TrimRight(complete, "\n ") || len(processEnds) == 0 {
		return nil, "", false
	}
	final = complete[toolTextEnd:]
	if strings.TrimSpace(final) == "" {
		return nil, "", false
	}
	process = make([]string, 0, len(processEnds))
	start := 0
	for i, end := range processEnds {
		if end <= start || end > toolTextEnd || strings.TrimSpace(streamed[start:end]) == "" {
			return nil, "", false
		}
		if i == len(processEnds)-1 {
			// Keep any whitespace that arrived between consecutive tools
			// without creating another visible segment for it.
			end = toolTextEnd
		}
		process = append(process, streamed[start:end])
		start = end
	}
	return process, final, true
}
