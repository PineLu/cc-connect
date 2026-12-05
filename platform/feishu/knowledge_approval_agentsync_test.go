package feishu

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/cc-connect/core"
)

// Run with AGENTSYNC_BATCH_TEST_ROOT pointing to the AgentSync batch checkout.
// This uses real candidate/apply scripts in a disposable Git repository and
// exercises the callback router against a local Feishu CardKit server.
func TestKnowledgeApprovalAgentSyncBatchIntegration(t *testing.T) {
	src := os.Getenv("AGENTSYNC_BATCH_TEST_ROOT")
	if src == "" {
		t.Skip("set AGENTSYNC_BATCH_TEST_ROOT to the matching AgentSync checkout")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, action, final string }{
		{"approve", "write", "已写入"},
		{"skip", "skip", "已跳过，未写入"},
		{"changed-second", "write", "批次校验未通过，未写入"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			scripts := filepath.Join(root, "scripts")
			domain := filepath.Join(root, "knowledge", "demo")
			cache := t.TempDir()
			t.Setenv("AGENTSYNC_ROOT", root)
			t.Setenv("AGENTSYNC_KNOWLEDGE_CANDIDATE_DIR", cache)
			for _, dir := range []string{scripts, domain} {
				if err := os.MkdirAll(dir, 0700); err != nil {
					t.Fatal(err)
				}
			}
			write := func(path string, body []byte) {
				t.Helper()
				if err := os.WriteFile(path, body, 0600); err != nil {
					t.Fatal(err)
				}
			}
			for _, file := range []string{"knowledge-candidate.js", "knowledge-apply.js", "check-repo.js"} {
				body, err := os.ReadFile(filepath.Join(src, "scripts", file))
				if err != nil {
					t.Fatal(err)
				}
				write(filepath.Join(scripts, file), body)
			}
			write(filepath.Join(scripts, "package.json"), []byte(`{"scripts":{"check:knowledge":"node check-repo.js --knowledge"}}`))
			gateway := filepath.Join(domain, "demo-knowledge.md")
			const before = "# Demo\n"
			write(gateway, []byte(before))
			for _, name := range []string{"RULES.md", "SOP-INDEX.md"} {
				write(filepath.Join(root, "knowledge", name), []byte("# "+name+"\n"))
			}
			init := exec.Command("git", "init", "-q", root)
			if out, err := init.CombinedOutput(); err != nil {
				t.Fatalf("fixture setup: %v %s", err, out)
			}

			started := time.Now()
			var output []string
			knowledgeIDs := []string{"demo.fact.alpha", "demo.fact.beta"}
			const tail = "完整摘要末尾"
			summaries := []string{"隔离样例1" + strings.Repeat("测", 330) + tail, "隔离样例2"}
			for i, kbID := range knowledgeIDs {
				args := []string{filepath.Join(scripts, "knowledge-candidate.js"),
					"--id=" + kbID, "--domain=demo", "--type=fact",
					fmt.Sprintf("--title=联测条目%d", i+1), "--summary=" + summaries[i],
					"--evidence=本地集成测试", "--scope=测试仓库"}
				if i == 1 {
					args = append(args, "--preview-title=这是一条短标题", "--preview-summary=这是可复用结论", "--preview-usage=这是下次如何用")
				}
				cmd := exec.Command(node, args...)
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("generate fixture: %v %s", err, out)
				}
				output = append(output, strings.TrimSpace(string(out)))
			}
			ids, visible, bad := core.ExtractKnowledgeCandidateReceipts(strings.Join(output, "\n"))
			if bad || len(ids) != 2 || strings.Contains(visible, ids[0]) || strings.Contains(visible, ids[1]) {
				t.Fatal("both receipts must be parsed but remain hidden")
			}

			updates := make(chan string, 10)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
					fmt.Fprintln(w, `{"code":0,"expire":7200,"tenant_access_token":"fixture"}`)
				case r.Method == http.MethodPut && r.URL.Path == "/open-apis/cardkit/v1/cards/card_fixture":
					var req struct{ Card struct{ Data string } }
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						http.Error(w, "invalid JSON", 400)
						return
					}
					updates <- req.Card.Data
					fmt.Fprintln(w, `{"code":0}`)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			platform, err := New(map[string]any{
				"app_id": "cli_kb_batch_" + tc.name, "app_secret": "fixture-secret", "allow_from": "*",
				"domain": srv.URL, "enable_feishu_card": true, "knowledge_approval_root": root, "knowledge_approval_node": node,
			})
			if err != nil {
				t.Fatal(err)
			}
			p := platform.(*interactivePlatform)
			next := func() string {
				t.Helper()
				select {
				case s := <-updates:
					return s
				case <-time.After(10 * time.Second):
					t.Fatal("missing CardKit update on original entity")
					return ""
				}
			}

			base := `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"原回复"},{"tag":"hr"},{"tag":"markdown","text_size":"notation","content":"原脚注"}]}}`
			rc := replyContext{messageID: "om_trigger", chatID: "oc_test_chat", requesterOpenID: "ou_owner"}
			h := &feishuPreviewHandle{messageID: "om_test_message", chatID: rc.chatID, cardID: "card_fixture"}
			p.AttachInlineKnowledgeApproval(context.Background(), rc, h, base, ids, started)
			card := next()
			for _, want := range []string{"知识候选 · 2 条", "写入全部 2 条", "联测条目1", "联测条目2", "隔离样例1", "隔离样例2", "查看原文", "这是一条短标题", "这是可复用结论", "这是下次如何用", tail, "原脚注", "原回复"} {
				if !strings.Contains(card, want) {
					t.Fatalf("preview missing %q: %s", want, card)
				}
			}
			if strings.Contains(card, ids[0]) || strings.Contains(card, ids[1]) {
				t.Fatal("preview leaked candidate UUID")
			}

			svc := p.knowledgeApproval
			svc.mu.Lock()
			nonce := svc.candidates[ids[0]]
			shared := nonce != "" && svc.candidates[ids[1]] == nonce
			svc.mu.Unlock()
			if !shared {
				t.Fatal("preview not bound to exactly one batch token")
			}
			action := "kb-approval:" + tc.action + ":" + nonce
			other, err := p.onCardAction(cardActionEventWithKey("ou_other", action, ""))
			if err != nil || other == nil || other.Toast == nil || !strings.Contains(other.Toast.Content, "仅原发起人") {
				t.Fatal("foreign click was not blocked")
			}
			if tc.name == "changed-second" {
				path := filepath.Join(cache, ids[1]+".json")
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				write(path, append(body, '\n'))
			}
			owner, err := p.onCardAction(cardActionEventWithKey("ou_owner", action, ""))
			if err != nil || owner == nil || owner.Toast == nil {
				t.Fatal("owner click not accepted")
			}
			if tc.action == "write" && !strings.Contains(next(), "正在校验并写入") {
				t.Fatal("missing in-progress state")
			}
			last := next()
			if !strings.Contains(last, tc.final) || !strings.Contains(last, "原脚注") || strings.Contains(last, "kb-approval:") {
				t.Fatalf("wrong terminal card: %s", last)
			}
			for i, kbID := range knowledgeIDs {
				target := filepath.Join(domain, "entries", "fact", kbID+".md")
				if tc.name == "approve" {
					out, err := os.ReadFile(target)
					if err != nil || !strings.Contains(string(out), kbID) || !strings.Contains(string(out), summaries[i]) || strings.Contains(string(out), "这是可复用结论") {
						t.Fatalf("candidate missing: %s %v", kbID, err)
					}
				} else if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatalf("unexpected write on %s: %v", tc.name, err)
				}
			}
			gatewayText, err := os.ReadFile(gateway)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "approve" {
				index, err := os.ReadFile(filepath.Join(domain, "entries", "index.md"))
				if err != nil || !strings.Contains(string(index), "共 2 条") || !strings.Contains(string(gatewayText), "共 2 条") {
					t.Fatal("index or gateway does not match the committed batch")
				}
			} else if string(gatewayText) != before {
				t.Fatal("skipped or rejected batch modified the gateway")
			}
		})
	}
}
