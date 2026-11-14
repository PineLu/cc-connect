package feishu

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func richHeader(t *testing.T, data string) string {
	t.Helper()
	var payload struct {
		Header struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
		} `json:"header"`
	}
	if err := json.Unmarshal([]byte(data), &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Header.Title.Content
}

func TestRichCountsCompletionTitlePreview(t *testing.T) {
	p := &Platform{}
	for _, tt := range []struct {
		body string
		want string
	}{
		{"pwd 和 echo 已执行成功。", "Done · pwd 和 echo 已执行成功。"},
		{"## 最终结论\n\n**已执行**命令。", "Done · 最终结论"},
		{"[查看结论](https://example.com/summary) 已完成", "Done · 查看结论 已完成"},
		{"```bash\nrm -rf /tmp/scratch\n```\n\n**操作完成**", "Done · 操作完成"},
		{"", "Done"},
		{"| A | B |\n|---|---|\n| 1 | 2 |", "Done"},
	} {
		got := richHeader(t, p.BuildRichCardCounts(core.CardStatusDone, "", 2, 1, tt.body, false, ""))
		if got != tt.want {
			t.Errorf("body=%q: got title %q, want %q", tt.body, got, tt.want)
		}
	}
	long := strings.Repeat("结果", 25)
	got := richHeader(t, p.BuildRichCardCounts(core.CardStatusDone, "", 1, 2, long, false, ""))
	if !strings.HasSuffix(got, "…") || len([]rune(got)) > len([]rune("Done · "))+29 {
		t.Fatalf("long completion title not truncated: %q", got)
	}
	if got := richHeader(t, p.BuildRichCardCounts(core.CardStatusWorking, "耗时 4秒", 2, 1, "preview", true, "")); !strings.Contains(got, "耗时 4秒") {
		t.Fatalf("running title lost elapsed: %q", got)
	}
	if got := richHeader(t, p.BuildRichCard(core.CardStatusDone, "", nil, "full mode response", false, "")); got != "Done" {
		t.Fatalf("full mode title changed unexpectedly: %q", got)
	}
}
