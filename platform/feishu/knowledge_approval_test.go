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
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testKnowledgeID = "98f3680d-a2f7-42a9-8e91-64dfa46565fe"
const testKnowledgeMarker = "<!-- cc-knowledge-candidate:" + testKnowledgeID + " -->"

func TestKnowledgeApprovalPrepareFinalOnly(t *testing.T) {
	p := &Platform{knowledgeApproval: &knowledgeApprovalService{}}
	rc := replyContext{chatID: "oc_origin", messageID: "om_trigger", requesterOpenID: "ou_owner"}
	for _, tc := range []struct {
		name, body string
		allowed    bool
	}{
		{"none", "结论", false},
		{"terminal", "结论\n" + testKnowledgeMarker, true},
		{"terminal-newline", "结论\n" + testKnowledgeMarker + "\n", true},
		{"quoted-id", "结论\n<!-- cc-knowledge-candidate id=\"" + testKnowledgeID + "\" -->", true},
		{"not-terminal", testKnowledgeMarker + "\n结论", false},
		{"multiple", "结论\n" + testKnowledgeMarker + "\n" + testKnowledgeMarker, false},
		{"no-visible-delivery", testKnowledgeMarker, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, cb := p.PrepareFinalReplyFollowup(rc, tc.body, time.Now())
			if (cb != nil) != tc.allowed || strings.Contains(body, "cc-knowledge-candidate:") {
				t.Fatalf("visible=%q callback=%v", body, cb != nil)
			}
		})
	}
	for _, c := range []replyContext{{}, {chatID: "oc_origin", messageID: "om_trigger"}} {
		if _, cb := p.PrepareFinalReplyFollowup(c, "结论\n"+testKnowledgeMarker, time.Now()); cb != nil {
			t.Fatal("missing origin allowed")
		}
	}
}

func TestKnowledgeApprovalClaimBindsOriginAndGrantsOnce(t *testing.T) {
	now := time.Now()
	a := &knowledgeApproval{nonce: "card", owner: "ou_owner", chat: "oc_origin", message: "om_card", state: "pending", candidate: knowledgeCandidate{Created: now}}
	s := &knowledgeApprovalService{pending: map[string]*knowledgeApproval{a.nonce: a}}
	for _, keys := range [][3]string{{"oc_other", "om_card", "ou_owner"}, {"oc_origin", "om_other", "ou_owner"}, {"oc_origin", "om_card", "ou_intruder"}} {
		if _, status, start := s.claim("write", a.nonce, keys[0], keys[1], keys[2], now); status != "denied" || start {
			t.Fatalf("redirected click = %s, %v", status, start)
		}
	}
	var workers atomic.Int32
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, start := s.claim("write", a.nonce, a.chat, a.message, a.owner, now); start {
				workers.Add(1)
			}
		}()
	}
	wg.Wait()
	if workers.Load() != 1 {
		t.Fatalf("workers = %d", workers.Load())
	}
	if _, status, start := s.claim("skip", a.nonce, a.chat, a.message, a.owner, now); status != "writing" || start {
		t.Fatalf("repeat changed action: %s %v", status, start)
	}
}

func TestKnowledgeApprovalCallbackRejectsForeignRequesterOnSharedThread(t *testing.T) {
	p, _ := newAllowFromTestPlatform(t, "*")
	a := &knowledgeApproval{nonce: "card", owner: "ou_owner", chat: "oc_test_chat", message: "om_test_message", state: "pending", candidate: knowledgeCandidate{Created: time.Now(), Title: "测试标题", Summary: "<at id=all>only data</at>", Scope: "测试范围"}}
	p.knowledgeApproval = &knowledgeApprovalService{pending: map[string]*knowledgeApproval{a.nonce: a}}
	thread := "feishu:oc_test_chat:thread:omt_shared"
	resp, err := p.onCardAction(cardActionEventWithKey("ou_intruder", "kb-approval:write:card", thread))
	if err != nil || resp == nil || resp.Toast == nil || resp.Card != nil || a.state != "pending" {
		t.Fatal("shared thread bypassed explicit owner check")
	}
	resp, err = p.onCardAction(cardActionEventWithKey("ou_owner", "kb-approval:skip:card", thread))
	if err != nil || resp == nil || resp.Card == nil || a.state != "skipped" {
		t.Fatal("owner skip failed")
	}
	b, _ := json.Marshal(resp.Card.Data)
	if strings.Contains(string(b), "kb-approval:") || !strings.Contains(string(b), "plain_text") || !strings.Contains(string(b), "已跳过") {
		t.Fatalf("unexpected result card: %s", b)
	}
}

func TestKnowledgeApprovalExpiredDoesNotStart(t *testing.T) {
	now := time.Now()
	a := &knowledgeApproval{nonce: "card", owner: "owner", chat: "chat", message: "card", state: "pending", candidate: knowledgeCandidate{Created: now.Add(-25 * time.Hour)}}
	s := &knowledgeApprovalService{pending: map[string]*knowledgeApproval{a.nonce: a}}
	if _, state, start := s.claim("write", a.nonce, a.chat, a.message, a.owner, now); state != "expired" || start {
		t.Fatalf("expired click = %s, %v", state, start)
	}
}

func TestKnowledgeApprovalOriginalThreadAndWriteRefresh(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "scripts"), 0700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(root, "scripts", "knowledge-apply.js")
	if err := os.WriteFile(script, nil, 0600); err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(root, "node-fixture")
	c := knowledgeCandidate{Success: true, ID: testKnowledgeID, Created: time.Now(), KnowledgeID: "demo.fact.approval", Domain: "demo", Title: "测试标题", Summary: "使用合成候选", Scope: "测试范围", Digest: strings.Repeat("a", 64)}
	raw, _ := json.Marshal(c)
	printf := func(s string) string { return "printf '%s\\n' '" + s + "'\n" }
	// The fake executable enforces digest and approval args. Separate
	// AgentSync testing exercises real knowledge-apply in a disposable repo.
	sh := "#!/bin/sh\ncase \"$2\" in\n --inspect-candidate) " + printf(string(raw)) + ";;\n"
	sh += " --candidate-id=*) [ \"$3\" = '--expected-sha256=" + c.Digest + "' ] && [ \"$4\" = '--approval-message=写入知识库' ] && [ \"$5\" = '--write' ] || exit 11\n"
	sh += printf(`{"success":true,"dry_run":false,"knowledge_id":"demo.fact.approval"}`) + ";;\nesac\n"
	if err := os.WriteFile(node, []byte(sh), 0700); err != nil {
		t.Fatal(err)
	}
	replies := make(chan map[string]any, 1)
	updates := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			fmt.Fprintln(w, `{"code":0,"expire":7200,"tenant_access_token":"test-token"}`)
		case "/open-apis/im/v1/messages/om_trigger/reply":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "invalid JSON", 400)
				return
			}
			replies <- body
			fmt.Fprintln(w, `{"code":0,"data":{"message_id":"om_test_message","thread_id":"omt_original"}}`)
		case "/open-apis/im/v1/messages/om_test_message":
			var body struct{ Content string }
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "invalid JSON", 400)
				return
			}
			updates <- body.Content
			fmt.Fprintln(w, `{"code":0}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	platform, err := New(map[string]any{"app_id": "cli_kb_fixture", "app_secret": "fixture-secret", "allow_from": "*", "domain": srv.URL, "enable_feishu_card": true, "knowledge_approval_root": root, "knowledge_approval_node": node})
	if err != nil {
		t.Fatal(err)
	}
	p := platform.(*interactivePlatform)
	rctx := replyContext{messageID: "om_trigger", chatID: "oc_test_chat", threadID: "omt_original", replyInThread: true, requesterOpenID: "ou_owner"}
	_, followup := p.PrepareFinalReplyFollowup(rctx, "正常结论\n"+testKnowledgeMarker, time.Now().Add(-time.Second))
	if followup == nil {
		t.Fatal("valid followup missing")
	}
	followup(context.Background())
	select {
	case b := <-replies:
		if b["reply_in_thread"] != true || b["msg_type"] != "interactive" || !strings.Contains(fmt.Sprint(b["content"]), "知识库写入确认") {
			t.Fatalf("not original thread card: %v", b)
		}
	case <-time.After(time.Second):
		t.Fatal("no thread reply")
	}
	// Pending map ties the click token to the returned card message ID.
	p.knowledgeApproval.mu.Lock()
	nonce := p.knowledgeApproval.candidates[c.ID]
	p.knowledgeApproval.mu.Unlock()
	if nonce == "" {
		t.Fatal("pending card was not registered")
	}
	resp, err := p.onCardAction(cardActionEventWithKey("ou_owner", "kb-approval:write:"+nonce, ""))
	if err != nil || resp == nil || resp.Toast == nil {
		t.Fatal("owner click not acknowledged")
	}
	for _, want := range []string{"正在写入", "已写入知识库"} {
		select {
		case content := <-updates:
			if !strings.Contains(content, want) || strings.Contains(content, "kb-approval:") {
				t.Fatalf("unexpected patch: %s", content)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("missing patch: %s", want)
		}
	}
}

func TestKnowledgeApprovalMarkerIsNotShownInRichPreview(t *testing.T) {
	for _, marker := range []string{"<!-- cc-knowledge-candi", "<!-- cc-knowledge-candidate:98f3680d", testKnowledgeMarker} {
		if got := stripKnowledgeMarkerPreview("结论\n" + marker); got != "结论" {
			t.Fatalf("preview exposed %q", got)
		}
	}
	if got := stripKnowledgeMarkerPreview("结论\n<!-- another comment -->"); got != "结论\n<!-- another comment -->" {
		t.Fatalf("changed unrelated text %q", got)
	}
}

func TestKnowledgeApprovalInlinePreservesCardAndFooter(t *testing.T) {
	base := `{"schema":"2.0","header":{"title":{"tag":"plain_text","content":"已完成"}},"body":{"elements":[{"tag":"markdown","content":"执行过程"},{"tag":"markdown","content":"原正文"},{"tag":"hr"},{"tag":"markdown","text_size":"notation","content":"Claude · 3 步 · 用时 8 秒"}]}}`
	a := &knowledgeApproval{baseCard: base, nonce: "test", batch: []knowledgeCandidate{
		{Title: "工具展示", Domain: "cc-connect", Summary: "实际执行优先保留原文", Scope: "试点"},
		{Title: "原卡刷新", Domain: "cc-connect", Summary: "<at id=all>普通文本</at>", Scope: "回归", Replace: true},
	}}
	for _, state := range []string{"pending", "written", "skipped", "changed"} {
		out := knowledgeInlineCard(a, state)
		card, els, ok := decodeRichCard([]byte(out))
		if !ok || card["header"] == nil || len(els) != 6 {
			t.Fatalf("bad card for %s", state)
		}
		if want := (state == "pending"); strings.Contains(out, "kb-approval:write:test") != want || strings.Contains(out, "kb-approval:skip:test") != want {
			t.Fatalf("buttons got for %s: %s", state, out)
		}
		for i, want := range []string{"执行过程", "原正文"} {
			if els[i].(map[string]any)["content"] != want {
				t.Fatal("original content changed")
			}
		}
		if els[len(els)-1].(map[string]any)["content"] != "Claude · 3 步 · 用时 8 秒" {
			t.Fatal("footer changed")
		}
		panel := els[2].(map[string]any)
		wantTitle := "知识候选 · 2 条"
		if state == "pending" {
			if panel["tag"] != "column_set" || panel["flex_mode"] != "flow" {
				t.Fatalf("expected same-row layout with wrapping: %#v", panel)
			}
			outer := panel["columns"].([]any)
			panel = outer[0].(map[string]any)["elements"].([]any)[0].(map[string]any)
			actions := outer[1].(map[string]any)["elements"].([]any)[0].(map[string]any)
			cols := actions["columns"].([]any)
			for i, want := range []string{"写入全部 2 条", "不写入"} {
				c := cols[i].(map[string]any)
				b := c["elements"].([]any)[0].(map[string]any)
				if c["width"] != "auto" || b["tag"] != "button" || b["size"] != "small" || b["text"].(map[string]any)["content"] != want {
					t.Fatalf("button must be compact and outside the panel: %#v", c)
				}
			}
		} else {
			wantTitle += " · " + knowledgeInlineStatus(state)
		}
		if panel["tag"] != "collapsible_panel" || panel["expanded"] != false {
			t.Fatalf("candidate must start collapsed: %#v", panel)
		}
		panelTitle := panel["header"].(map[string]any)["title"].(map[string]any)["content"]
		if panelTitle != wantTitle {
			t.Fatalf("unexpected title: %v", panelTitle)
		}
		contents := panel["elements"].([]any)
		if len(contents) != 1 || contents[0].(map[string]any)["tag"] != "markdown" {
			t.Fatalf("expected a single Markdown block: %v", contents)
		}
		details := contents[0].(map[string]any)["content"].(string)
		for _, want := range []string{"1. 工具展示", "实际执行优先保留原文", "2. 原卡刷新", "拟更新", "&lt;at id=all&gt;普通文本"} {
			if !strings.Contains(details, want) {
				t.Fatalf("lost candidate detail %q", want)
			}
		}
		original := els[3].(map[string]any)
		originalTitle := original["header"].(map[string]any)["title"].(map[string]any)["content"]
		originalText := original["elements"].([]any)[0].(map[string]any)["content"].(string)
		if originalTitle != "查看原文" || original["expanded"] != false ||
			!strings.Contains(originalText, "适用范围：试点") || strings.Contains(details, "适用范围") {
			t.Fatal("original candidate details are not separately collapsed")
		}
		if strings.Contains(details, "<at") || strings.Contains(originalText, "<at") {
			t.Fatal("candidate injected interactive Markdown")
		}
	}
	a.baseCard = strings.Replace(base, "原正文", strings.Repeat("x", maxRichCardJSONBytes-20), 1)
	if knowledgeInlineCard(a, "pending") != "" {
		t.Fatal("oversized card was changed")
	}
}

func TestKnowledgeApprovalBriefSingleAndFallback(t *testing.T) {
	c := knowledgeCandidate{Title: strings.Repeat("标", 22), Summary: "真实第一句。第二句不进摘要。", PreviewTitle: "候选短标题", PreviewSummary: "第一句结论", PreviewUsage: "核对失败率"}
	title, conclusion, usage := knowledgeCardPreview(c)
	if title != c.PreviewTitle || conclusion != c.PreviewSummary || usage != c.PreviewUsage {
		t.Fatal("valid preview was not used")
	}
	a := &knowledgeApproval{baseCard: `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"回复"}]}}`, batch: []knowledgeCandidate{c}, nonce: "test"}
	card := knowledgeInlineCard(a, "pending")
	if !strings.Contains(card, "**候选短标题**") || strings.Contains(card, "**1. ") {
		t.Fatal("single item must not be numbered")
	}
	c.PreviewSummary = strings.Repeat("字", 41)
	title, conclusion, usage = knowledgeCardPreview(c)
	if title != strings.Repeat("标", 17)+"…" || conclusion != "真实第一句。" || usage != "" {
		t.Fatal("invalid preview must fall back to literal text")
	}
}

func TestKnowledgeApprovalFullPreviewCapacityNeverAuthorizes(t *testing.T) {
	a := &knowledgeApproval{
		baseCard: `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"原正文"}]}}`,
		nonce:    "test",
		batch:    []knowledgeCandidate{{Title: "指标说明", Summary: strings.Repeat("超", maxRichCardJSONBytes), Scope: "测试"}},
	}
	if knowledgeInlineCard(a, "pending") != "" {
		t.Fatal("oversized original unexpectedly allowed approval")
	}
	out := knowledgeInlineCard(a, "preview_capacity")
	if !strings.Contains(out, "原文超出卡片容量") || !strings.Contains(out, "指标说明") || strings.Contains(out, "kb-approval:") {
		t.Fatal("capacity fallback must preserve the brief without offering write controls")
	}
}

func TestKnowledgeApprovalBatchReservationAndExpiry(t *testing.T) {
	now := time.Now()
	s := &knowledgeApprovalService{pending: map[string]*knowledgeApproval{}, candidates: map[string]string{}}
	a := &knowledgeApproval{nonce: "a", state: "pending", owner: "owner", chat: "chat", message: "card",
		batch: []knowledgeCandidate{{ID: "first", Created: now}, {ID: "second", Created: now.Add(-knowledgeApprovalTTL + time.Second)}}}
	if !s.register(a, now) || s.candidates["first"] != "a" || s.candidates["second"] != "a" {
		t.Fatal("batch did not reserve all members")
	}
	b := &knowledgeApproval{nonce: "b", state: "pending", batch: []knowledgeCandidate{{ID: "third", Created: now}, {ID: "second", Created: now}}}
	if s.register(b, now) || s.candidates["third"] != "" {
		t.Fatal("overlapping batch reserved a partial set")
	}
	if _, state, start := s.claim("write", "a", a.chat, a.message, a.owner, now.Add(2*time.Second)); state != "expired" || start {
		t.Fatalf("expired batch member failed to block write: %s %v", state, start)
	}
	if !s.register(b, now.Add(2*time.Second)) || s.candidates["first"] != "" || s.candidates["second"] != "b" {
		t.Fatal("expired batch did not release all members")
	}
}

func TestKnowledgeApprovalBatchUsesOneBoundApplyCall(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CC_KNOWLEDGE_TEST_ROOT", root)
	node := filepath.Join(root, "node")
	shell := `#!/bin/sh
printf '%s\n' "$2" "$3" "$4" >> "$CC_KNOWLEDGE_TEST_ROOT/calls"
printf '%s\n' '{"success":true,"dry_run":false,"knowledge_ids":["demo.fact.first","demo.fact.second"]}'
`
	if err := os.WriteFile(node, []byte(shell), 0700); err != nil {
		t.Fatal(err)
	}
	s := &knowledgeApprovalService{root: root, node: node}
	batch := []knowledgeCandidate{
		{ID: "first", KnowledgeID: "demo.fact.first", Digest: strings.Repeat("a", 64)},
		{ID: "second", KnowledgeID: "demo.fact.second", Digest: strings.Repeat("b", 64), Replace: true},
	}
	if state := s.applyBatch(batch); state != "written" {
		t.Fatalf("apply = %s", state)
	}
	body, err := os.ReadFile(filepath.Join(root, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(body)), "\n")
	want := `--batch-json=[{"id":"first","digest":"` + batch[0].Digest + `","replace":false},{"id":"second","digest":"` + batch[1].Digest + `","replace":true}]`
	if len(lines) != 3 || lines[0] != want || lines[1] != "--approval-message=写入知识库" || lines[2] != "--write" {
		t.Fatalf("unexpected script invocation: %s", body)
	}
}

func TestKnowledgeApprovalInspectionNotice(t *testing.T) {
	base := `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"原正文"},{"tag":"hr"},{"tag":"markdown","text_size":"notation","content":"原脚注"}]}}`
	now := time.Now()
	current := knowledgeCandidate{Created: now, KnowledgeID: "test"}
	for _, tc := range []struct {
		candidate knowledgeCandidate
		err       error
		seen      bool
		want      knowledgeInspectionFailure
	}{
		{current, nil, false, ""},
		{current, nil, true, "duplicate_item"},
		{knowledgeCandidate{Created: now.Add(-2 * time.Minute)}, nil, false, "outside_turn"},
		{current, knowledgeInspectionCommandFailure(&exec.ExitError{Stderr: []byte(`{"error_code":"not_found","message":"private detail"}`)}), false, "not_found"},
		{current, knowledgeInspectionCommandFailure(&exec.ExitError{Stderr: []byte(`{"error_code":"expired"}`)}), false, "expired"},
		{current, knowledgeInspectionCommandFailure(&exec.ExitError{Stderr: []byte(`{"error_code":"unexpected_private_detail"}`)}), false, "inspection_failed"},
		{current, knowledgeInspectionFailure("invalid_fields"), false, "invalid_fields"},
	} {
		reason := knowledgeInlineInspectionReason(tc.candidate, tc.err, now.Add(-time.Minute), now, map[string]bool{"test": tc.seen})
		if reason != tc.want {
			t.Fatalf("reason=%q, want %q", reason, tc.want)
		}
		if reason == "" {
			continue
		}
		out := knowledgeInlineCardWithNotice(base, reason)
		_, els, ok := decodeRichCard([]byte(out))
		if !ok || len(els) != 4 || els[0].(map[string]any)["content"] != "原正文" || els[3].(map[string]any)["content"] != "原脚注" ||
			!strings.Contains(out, "知识候选未挂载") || strings.Contains(out, "kb-approval:") || strings.Contains(out, "private") {
			t.Fatalf("unexpected failure card %q", out)
		}
	}
}
