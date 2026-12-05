package core

import (
	"encoding/json"
	"regexp"
	"strings"
)

const MaxKnowledgeCandidatesPerTurn = 8

var candidateReceiptID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ExtractKnowledgeCandidateReceipts reads the original, untruncated tool output.
// It does not grant anything: the receiving platform reopens and validates
// the candidate, binds it to a card, and requires a real owner click.
func ExtractKnowledgeCandidateReceipts(raw string) (ids []string, display string, overflow bool) {
	if !strings.Contains(raw, "agentsync.knowledge-candidate.v1") {
		return nil, raw, false
	}
	if len(raw) > 64*1024 {
		return nil, "候选回执超过可处理大小", true
	}
	lines := strings.Split(raw, "\n")
	seen := make(map[string]bool)
	for i, line := range lines {
		var q struct {
			Kind    string `json:"receipt_type"`
			ID      string `json:"candidate_id"`
			Success bool
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &q) != nil || q.Kind != "agentsync.knowledge-candidate.v1" || !q.Success || !candidateReceiptID.MatchString(q.ID) {
			continue
		}
		lines[i] = "已生成待确认的知识候选"
		if seen[q.ID] || overflow {
			continue
		}
		if len(ids) == MaxKnowledgeCandidatesPerTurn {
			overflow = true
			continue
		}
		seen[q.ID] = true
		ids = append(ids, q.ID)
	}
	return ids, strings.Join(lines, "\n"), overflow
}
