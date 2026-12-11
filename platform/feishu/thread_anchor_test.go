package feishu

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestThreadAnchorColdDeliveryReusesOriginalTopicAfterRestart(t *testing.T) {
	type sentRequest struct {
		Path     string
		InThread bool
	}
	sends := make(chan sentRequest, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"t-thread-test","expire":7200}`))
			return
		}
		var body struct {
			InThread bool `json:"reply_in_thread"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode send: %v", err)
		}
		select {
		case sends <- sentRequest{r.URL.Path, body.InThread}:
		default:
			t.Error("unexpected extra send")
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_sent","thread_id":"omt_topic"}}`))
	}))
	defer server.Close()

	dataDir := t.TempDir()
	makePlatform := func(project, app string) *Platform {
		p, err := newPlatform("feishu", server.URL, map[string]any{
			"app_id": app, "app_secret": "test", "cc_project": project, "cc_data_dir": dataDir,
			"enable_feishu_card": false, "session_key_strategy": "thread",
		})
		if err != nil {
			t.Fatal(err)
		}
		return p.(*Platform)
	}
	const key = "feishu:oc_chat:thread:omt_topic"
	p := makePlatform("test", "cli_test")
	silent := true
	job := &core.CronJob{ID: "thread-test", SessionKey: key, Exec: "echo cron-result", WorkDir: dataDir, Silent: &silent}
	run := func(p *Platform) error {
		return core.NewEngine("test", nil, []core.Platform{p}, "", core.LangEnglish).ExecuteCronJob(job)
	}
	if err := run(p); err == nil || !strings.Contains(err.Error(), "no saved message ID") {
		t.Fatalf("missing anchor should fail the cron before send, got %v", err)
	}
	if len(sends) != 0 {
		t.Fatal("missing anchor must not send to the group")
	}
	msg := &larkim.EventMessage{ThreadId: stringPtr("omt_topic"), RootId: stringPtr("om_root"), MessageId: stringPtr("om_incoming"), ChatType: stringPtr("group")}
	if rc := p.makeReplyContext(msg, "om_incoming", "oc_chat", key); rc.messageID != "om_incoming" {
		t.Fatalf("live reply should keep the incoming message: %+v", rc)
	}

	p = makePlatform("test", "cli_test") // New instance, no in-memory aliases.
	v, err := p.ReconstructReplyCtx(key)
	if err != nil {
		t.Fatal(err)
	}
	if rc := v.(replyContext); rc.sessionKey != key || rc.threadID != "omt_topic" || rc.messageID != "om_root" {
		t.Fatalf("unexpected reconstructed context: %+v", rc)
	}
	if err := run(p); err != nil {
		t.Fatal(err)
	}
	select {
	case request := <-sends:
		if request.Path != "/open-apis/im/v1/messages/om_root/reply" || !request.InThread {
			t.Fatalf("unexpected send: %+v", request)
		}
	default:
		t.Fatal("no cron reply sent")
	}
	if len(sends) != 0 {
		t.Fatal("cron sent more than one reply")
	}

	for _, tc := range []struct {
		p   *Platform
		key string
	}{
		{p, "feishu:oc_other:thread:omt_topic"},
		{makePlatform("test", "cli_other"), key},
		{makePlatform("other", "cli_test"), key},
	} {
		if _, err := tc.p.ReconstructReplyCtx(tc.key); err == nil {
			t.Fatalf("should not reuse another chat, bot, or project's anchor: %s", tc.key)
		}
	}
	if rc, err := p.ReconstructReplyCtx("feishu:oc_chat"); err != nil || p.shouldUseThreadOrReplyAPI(rc.(replyContext)) {
		t.Fatalf("group delivery should still work: %v, %v", rc, err)
	}
	if rc, err := p.ReconstructReplyCtx("feishu:oc_chat:thread:om_trigger"); err != nil || rc.(replyContext).messageID != "om_trigger" {
		t.Fatalf("temporary message ID should remain usable: %v, %v", rc, err)
	}
	p.noReplyToTrigger = true
	if _, err := p.ReconstructReplyCtx(key); err == nil {
		t.Fatal("a thread target must not fall back to the group when replies are disabled")
	}
}
