package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/chenhg5/cc-connect/core"
	"github.com/google/uuid"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

const knowledgeApprovalTTL = 24 * time.Hour
const knowledgeApprovalLimit = 128

const knowledgeUUID = `[0-9a-f]{8}-[0-9a-f]{4}-[1-5][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}`

// The canonical footer uses a colon. Claude may serialize its id like a tag,
// so accept that exact equivalent form as well, with the same turn checks.
var knowledgeMarker = regexp.MustCompile(`(?m)^<!-- cc-knowledge-candidate(?::(` + knowledgeUUID + `)| id="(` + knowledgeUUID + `)") -->[\t ]*\r?$`)
var knowledgeDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Serialize writes across Feishu bot instances in this process. The apply
// script rechecks its own knowledge snapshot inside this lock.
var knowledgeApplyMu sync.Mutex

type knowledgeCandidate struct {
	Success        bool
	ID             string    `json:"candidate_id"`
	Created        time.Time `json:"created_at"`
	KnowledgeID    string    `json:"knowledge_id"`
	Domain         string
	Title          string
	Summary        string
	Scope          string
	PreviewTitle   string `json:"preview_title"`
	PreviewSummary string `json:"preview_summary"`
	PreviewUsage   string `json:"preview_usage"`
	Digest         string
	Replace        bool
}

type knowledgeApproval struct {
	nonce, owner, chat, message string
	state                       string
	candidate                   knowledgeCandidate
	batch                       []knowledgeCandidate
	inlineHandle                *feishuPreviewHandle
	baseCard                    string
	patchMu                     sync.Mutex
}

func (a *knowledgeApproval) members() []knowledgeCandidate {
	if len(a.batch) != 0 {
		return a.batch
	}
	return []knowledgeCandidate{a.candidate}
}

func (a *knowledgeApproval) expired(now time.Time) bool {
	for _, c := range a.members() {
		if now.Sub(c.Created) >= knowledgeApprovalTTL {
			return true
		}
	}
	return false
}

type knowledgeApprovalService struct {
	root, node string
	mu         sync.Mutex
	pending    map[string]*knowledgeApproval
	candidates map[string]string
}

func newKnowledgeApprovalService(opts map[string]any) (*knowledgeApprovalService, error) {
	root, _ := opts["knowledge_approval_root"].(string)
	node, _ := opts["knowledge_approval_node"].(string)
	if root == "" && node == "" {
		return nil, nil
	}
	if !filepath.IsAbs(root) || !filepath.IsAbs(node) {
		return nil, fmt.Errorf("feishu knowledge approval requires absolute knowledge_approval_root and knowledge_approval_node")
	}
	for _, file := range []string{node, filepath.Join(root, "scripts", "knowledge-apply.js")} {
		st, err := os.Stat(file)
		if err != nil || !st.Mode().IsRegular() {
			return nil, fmt.Errorf("feishu knowledge approval executable or script unavailable")
		}
	}
	return &knowledgeApprovalService{root: root, node: node, pending: make(map[string]*knowledgeApproval), candidates: make(map[string]string)}, nil
}

func (s *knowledgeApprovalService) command(ctx context.Context, args ...string) *exec.Cmd {
	argv := append([]string{filepath.Join(s.root, "scripts", "knowledge-apply.js")}, args...)
	var cmd *exec.Cmd
	if ctx == nil {
		cmd = exec.Command(s.node, argv...)
	} else {
		cmd = exec.CommandContext(ctx, s.node, argv...)
	}
	cmd.Dir = s.root
	// Fix the workspace to the configured, trusted repository, not an agent argument.
	cmd.Env = append(os.Environ(), "AGENTSYNC_ROOT="+s.root, "PATH="+filepath.Dir(s.node)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return cmd
}

type knowledgeInspectionFailure string

func (e knowledgeInspectionFailure) Error() string { return string(e) }

func knowledgeInspectionCommandFailure(err error) knowledgeInspectionFailure {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		var reply struct {
			Code string `json:"error_code"`
		}
		if json.Unmarshal(exit.Stderr, &reply) == nil {
			switch reply.Code {
			case "not_found":
				return "not_found"
			case "expired", "candidate_expired":
				return "expired"
			}
		}
	}
	return "inspection_failed"
}

func (s *knowledgeApprovalService) inspect(ctx context.Context, id string) (knowledgeCandidate, error) {
	out, err := s.command(ctx, "--inspect-candidate", "--candidate-id="+id).Output()
	var c knowledgeCandidate
	if err != nil {
		return c, knowledgeInspectionCommandFailure(err)
	}
	if json.Unmarshal(out, &c) != nil || !c.Success || c.ID != id || !knowledgeDigest.MatchString(c.Digest) {
		return c, knowledgeInspectionFailure("invalid_receipt")
	}
	if !knowledgeField(c.Domain, 64) || !knowledgeField(c.KnowledgeID, 180) || !knowledgeField(c.Title, 96) ||
		!knowledgeField(c.Summary, 0) || !knowledgeField(c.Scope, 160) {
		return c, knowledgeInspectionFailure("invalid_fields")
	}
	return c, nil
}

// Limit only the visible preview, never the approved candidate snapshot.
func knowledgeSummaryPreview(summary string) string {
	const limit = 320
	const suffix = "…（摘要已省略，写入时保留原文）"
	summary = strings.Join(strings.Fields(summary), " ")
	if utf8.RuneCountInString(summary) <= limit {
		return summary
	}
	return string([]rune(summary)[:limit-utf8.RuneCountInString(suffix)]) + suffix
}

func knowledgeField(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && (limit == 0 || utf8.RuneCountInString(s) <= limit) &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' || unicode.Is(unicode.Cf, r) }) < 0
}

// The ID is an internal reference, not visible chat text. Streaming may
// split the marker across chunks, so also suppress its unfinished last line.
func stripKnowledgeMarkerPreview(body string) string {
	const prefix = "<!-- cc-knowledge-candidate"
	if !strings.Contains(body, "<!-- cc-knowledge") {
		return body
	}
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, prefix) || i == len(lines)-1 && len(line) >= len("<!-- cc-knowledge") && strings.HasPrefix(prefix, line) {
			lines[i] = ""
		}
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\r\n")
}

func (p *Platform) PrepareFinalReplyFollowup(rawCtx any, body string, startedAt time.Time) (string, func(context.Context)) {
	matches := knowledgeMarker.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return body, nil
	}
	visible := strings.TrimRight(knowledgeMarker.ReplaceAllString(body, ""), " \r\n\t")
	rc, ok := rawCtx.(replyContext)
	last := strings.TrimSpace(body[strings.LastIndex(strings.TrimRight(body, " \r\n\t"), "\n")+1:])
	if p.knowledgeApproval == nil || len(matches) != 1 || !knowledgeMarker.MatchString(last) || strings.TrimSpace(visible) == "" ||
		!ok || rc.chatID == "" || rc.messageID == "" || rc.requesterOpenID == "" {
		return visible, nil
	}
	id := matches[0][1]
	if id == "" {
		id = matches[0][2]
	}
	return visible, func(ctx context.Context) { p.sendKnowledgeApproval(ctx, rc, id, startedAt) }
}

func (p *Platform) sendKnowledgeApproval(ctx context.Context, rc replyContext, id string, startedAt time.Time) {
	s := p.knowledgeApproval
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	c, err := s.inspect(ctx, id)
	now := time.Now()
	if err != nil || c.Created.Before(startedAt.Add(-time.Second)) || c.Created.After(now.Add(5*time.Second)) {
		slog.Debug(p.tag() + ": not sending a knowledge confirmation for an unverified or out-of-turn candidate")
		return
	}
	s.mu.Lock()
	a := &knowledgeApproval{nonce: uuid.NewString(), owner: rc.requesterOpenID, chat: rc.chatID, state: "pending", candidate: c}
	if !s.register(a, now) {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	// Reply to the verified incoming message using its thread flags. Unlike
	// generic send fallbacks, this never creates a message in another chat.
	card, _ := json.Marshal(knowledgeApprovalCard(a, "pending"))
	res, err := p.replyMessage(ctx, rc, larkim.MsgTypeInteractive, string(card))
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || res.messageID == "" {
		a.state = "undelivered" // fail closed; never replay an ambiguous card delivery
		slog.Warn(p.tag() + ": knowledge confirmation card delivery was not confirmed")
		return
	}
	a.message = res.messageID
}

func knowledgeApprovalCard(a *knowledgeApproval, state string) map[string]any {
	header, color := "知识库写入确认", "blue"
	action := "新增"
	if a.candidate.Replace {
		action = "更新"
	}
	status := ""
	switch state {
	case "writing":
		header, status = "正在写入", "正在校验并写入，请稍候。"
	case "written":
		header, color, status = "已写入知识库", "green", "写入及校验均已完成。"
	case "skipped":
		header, color, status = "已跳过", "grey", "没有写入知识库。"
	case "expired":
		header, color, status = "候选已过期", "grey", "没有写入，请重新生成候选。"
	case "changed":
		header, color, status = "候选已变化", "orange", "没有写入，请重新生成并核对候选。"
	case "failed":
		header, color, status = "未能确认写入成功", "red", "请检查候选或知识库状态，不会自动重试。"
	}
	b := core.NewCard().Title(header, color)
	if state == "pending" {
		b.Buttons(core.CardButton{Text: "写入知识库", Type: "primary", Value: "kb-approval:write:" + a.nonce},
			core.CardButton{Text: "不写入", Type: "default", Value: "kb-approval:skip:" + a.nonce})
	}
	card := renderCardMap(b.Build(), "")
	elements, _ := card["elements"].([]map[string]any)
	// Candidate content is data, not Markdown (no mentions, links, or tags).
	data := fmt.Sprintf("%s · %s\n%s\n%s\n适用范围：%s", action, a.candidate.Domain, a.candidate.Title, knowledgeSummaryPreview(a.candidate.Summary), a.candidate.Scope)
	if state == "pending" {
		data += "\n\n只确认这一条；不点也能继续聊天。"
	} else if status != "" {
		data += "\n\n" + status
	}
	card["elements"] = append([]map[string]any{{"tag": "div", "text": plainText(data)}}, elements...)
	card["config"] = map[string]any{"wide_screen_mode": true, "update_multi": true}
	return card
}

// register requires the service lock and reserves an entire batch or none.
func (s *knowledgeApprovalService) register(a *knowledgeApproval, now time.Time) bool {
	for nonce, old := range s.pending {
		if old.state == "writing" || !old.expired(now) {
			continue
		}
		delete(s.pending, nonce)
		for _, c := range old.members() {
			delete(s.candidates, c.ID)
		}
	}
	if len(s.pending) >= knowledgeApprovalLimit {
		return false
	}
	for _, c := range a.members() {
		if _, exists := s.candidates[c.ID]; exists {
			return false
		}
	}
	s.pending[a.nonce] = a
	for _, c := range a.members() {
		s.candidates[c.ID] = a.nonce
	}
	return true
}

func (s *knowledgeApprovalService) claim(action, nonce, chat, message, user string, now time.Time) (*knowledgeApproval, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.pending[nonce]
	if a == nil {
		return nil, "unknown", false
	}
	if a.chat != chat || a.message == "" || a.message != message || a.owner != user {
		return nil, "denied", false
	}
	if a.state != "pending" {
		return a, a.state, false
	}
	if a.expired(now) {
		a.state = "expired"
	} else if action == "skip" {
		a.state = "skipped"
	} else {
		a.state = "writing"
	}
	return a, a.state, a.state == "writing"
}

func (p *Platform) handleKnowledgeApproval(actionVal, chatID, messageID, userID string) *callback.CardActionTriggerResponse {
	s := p.knowledgeApproval
	if s == nil {
		return nil
	}
	parts := strings.Split(actionVal, ":")
	if len(parts) != 3 || (parts[1] != "write" && parts[1] != "skip") {
		return nil
	}
	a, state, start := s.claim(parts[1], parts[2], chatID, messageID, userID, time.Now())
	switch state {
	case "unknown":
		return nil // may belong to a sibling bot
	case "denied":
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "warning", Content: "仅原发起人可操作这张卡"}}
	case "writing":
		if start {
			go p.applyKnowledgeApproval(s, a)
		}
		return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "info", Content: "正在校验并写入"}}
	default:
		if a.inlineHandle != nil {
			go p.patchKnowledgeApproval(a, state)
			return &callback.CardActionTriggerResponse{Toast: &callback.Toast{Type: "info", Content: knowledgeInlineStatus(state)}}
		}
		return &callback.CardActionTriggerResponse{Card: &callback.Card{Type: "raw", Data: knowledgeApprovalCard(a, state)}}
	}
}

func (p *Platform) applyKnowledgeApproval(s *knowledgeApprovalService, a *knowledgeApproval) {
	p.patchKnowledgeApproval(a, "writing")
	state := "failed"
	if len(a.batch) > 0 {
		state = s.applyBatch(a.batch)
	} else {
		state = s.apply(a.candidate)
	}
	s.mu.Lock()
	a.state = state
	s.mu.Unlock()
	p.patchKnowledgeApproval(a, state)
}

func (s *knowledgeApprovalService) apply(c knowledgeCandidate) string {
	knowledgeApplyMu.Lock()
	defer knowledgeApplyMu.Unlock()
	// Give the existing apply script a chance to complete or roll back its
	// transaction. Never kill it just because Feishu's callback window ended.
	args := []string{"--candidate-id=" + c.ID, "--expected-sha256=" + c.Digest, "--approval-message=写入知识库", "--write"}
	if c.Replace {
		args = append(args, "--replace")
	}
	out, err := s.command(nil, args...).Output()
	if err == nil {
		var result struct {
			Success     bool
			DryRun      bool   `json:"dry_run"`
			KnowledgeID string `json:"knowledge_id"`
		}
		if json.Unmarshal(out, &result) == nil && result.Success && !result.DryRun && result.KnowledgeID == c.KnowledgeID {
			return "written"
		}
	}
	return knowledgeApplyFailure(err)
}

func (s *knowledgeApprovalService) applyBatch(batch []knowledgeCandidate) string {
	type item struct {
		ID      string `json:"id"`
		Digest  string `json:"digest"`
		Replace bool   `json:"replace"`
	}
	items := make([]item, 0, len(batch))
	for _, c := range batch {
		items = append(items, item{ID: c.ID, Digest: c.Digest, Replace: c.Replace})
	}
	payload, err := json.Marshal(items)
	if err != nil {
		return "failed"
	}
	knowledgeApplyMu.Lock()
	defer knowledgeApplyMu.Unlock()
	out, err := s.command(nil, "--batch-json="+string(payload), "--approval-message=写入知识库", "--write").Output()
	if err != nil {
		return knowledgeApplyFailure(err)
	}
	var result struct {
		Success bool     `json:"success"`
		DryRun  bool     `json:"dry_run"`
		IDs     []string `json:"knowledge_ids"`
	}
	if json.Unmarshal(out, &result) != nil || !result.Success || result.DryRun || len(result.IDs) != len(batch) {
		return "failed"
	}
	for i, c := range batch {
		if c.KnowledgeID != result.IDs[i] {
			return "failed"
		}
	}
	return "written"
}

func knowledgeApplyFailure(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		var failure struct {
			Code string `json:"error_code"`
		}
		if json.Unmarshal(exit.Stderr, &failure) == nil {
			switch failure.Code {
			case "candidate_expired", "not_found":
				return "expired"
			case "knowledge_changed", "knowledge_conflict", "duplicate_knowledge", "review_required":
				return "changed"
			case "rollback_failed":
				return "rollback_failed"
			}
		}
	}
	return "failed"
}

func (p *Platform) patchKnowledgeApproval(a *knowledgeApproval, state string) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	if a.inlineHandle != nil {
		a.patchMu.Lock()
		defer a.patchMu.Unlock()
		card := knowledgeInlineCard(a, state)
		if card == "" || p.patchInlineSnapshot(ctx, a.inlineHandle, card) != nil {
			slog.Warn(p.tag()+": could not refresh inline knowledge confirmation", "state", state)
		}
		return
	}
	card, _ := json.Marshal(knowledgeApprovalCard(a, state))
	if err := p.patchCardMessage(ctx, a.message, string(card)); err != nil {
		slog.Warn(p.tag()+": could not refresh knowledge confirmation card", "state", state)
	}
}
