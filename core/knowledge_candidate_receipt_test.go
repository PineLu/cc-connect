package core

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestExtractKnowledgeCandidateReceiptHidesMetadata(t *testing.T) {
	const id = "98f3680d-a2f7-42a9-8e91-64dfa46565fe"
	const another = "98f3680d-a2f7-42a9-8e91-64dfa46565ff"
	line := func(id string) string {
		return fmt.Sprintf(`{"receipt_type":"agentsync.knowledge-candidate.v1","candidate_id":"%s","success":true,"summary":"private preview payload"}`, id)
	}
	got, out, overflow := ExtractKnowledgeCandidateReceipts("before\n" + line(id) + "\nafter")
	if overflow || !slices.Equal(got, []string{id}) || strings.Contains(out, id) || strings.Contains(out, "private preview") || !strings.Contains(out, "before\n已生成待确认的知识候选\nafter") {
		t.Fatalf("receipt = %q; display=%q", got, out)
	}
	if got, _, overflow := ExtractKnowledgeCandidateReceipts(line(id) + "\n" + line(another) + "\n" + line(id)); overflow || !slices.Equal(got, []string{id, another}) {
		t.Fatalf("batch=%q", got)
	}
	if got, _, _ := ExtractKnowledgeCandidateReceipts(`{"success":true,"candidate_id":"` + id + `"}`); len(got) != 0 {
		t.Fatalf("unmarked JSON=%q", got)
	}
}
