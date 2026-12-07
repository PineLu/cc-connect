package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	lark "github.com/larksuite/oapi-sdk-go/v3"
)

const invalidMentionMessage = "there is an invalid user resource (at/person) in your card; ErrorValue: ou_bad; "

func TestRetryInvalidCardMention(t *testing.T) {
	bad := `<at id=ou_bad></at>`
	good := `<at id=ou_good></at>`
	label := `<at user_id="ou_bad">值班同学</at>`
	example := "`" + bad + "`\n\n```\n" + bad + "\n```"
	md := bad + " " + good + "\n" + example
	raw := fmt.Sprintf(`{"schema":"2.0","body":{"elements":[
		{"tag":"markdown","content":%q},
		{"tag":"table","columns":[{"name":"mention","data_type":"markdown"}],"rows":[{"mention":%q,"meta":%q}]},
		{"tag":"button","value":{"content":%q}}]}}`, md, label, bad, bad)
	want := fmt.Sprintf(`{"schema":"2.0","body":{"elements":[
		{"tag":"markdown","content":%q},
		{"tag":"table","columns":[{"name":"mention","data_type":"markdown"}],"rows":[{"mention":"值班同学","meta":%q}]},
		{"tag":"button","value":{"content":%q}}]}}`, strings.Replace(md, bad, "（人员引用不可用）", 1), bad, bad)

	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"update error", fmt.Errorf("wrapped: %w", &feishuCardAPIError{Code: 100290, Msg: invalidMentionMessage}), true},
		{"reply error", &feishuSendAPIError{code: 230099, msg: "ext=ErrCode: 100290; ErrMsg: " + invalidMentionMessage}, true},
		{"unrelated code", &feishuCardAPIError{Code: 100291, Msg: invalidMentionMessage}, false},
		{"missing ID", &feishuCardAPIError{Code: 100290, Msg: "invalid user resource"}, false},
		{"different ID", &feishuCardAPIError{Code: 100290, Msg: strings.ReplaceAll(invalidMentionMessage, "ou_bad", "ou_other")}, false},
		{"ambiguous timeout", errors.New("timeout"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			failure := errors.New("retry failed")
			got, err := retryInvalidCardMention(raw, tc.err, func(payload string) error {
				calls++
				var expected, actual any
				if json.Unmarshal([]byte(want), &expected) != nil || json.Unmarshal([]byte(payload), &actual) != nil || !reflect.DeepEqual(actual, expected) {
					t.Errorf("unexpected payload: %s", payload)
				}
				return failure
			})
			if tc.want {
				if calls != 1 || err != failure {
					t.Fatalf("retry calls = %d, error = %v", calls, err)
				}
			} else if calls != 0 || got != raw || err != tc.err {
				t.Fatalf("unexpected change/retry: %d, %v", calls, err)
			}
		})
	}
}

func TestUpdateCardEntityRetriesInvalidMentionInPlace(t *testing.T) {
	var mu sync.Mutex
	var seq []int
	var cards []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			writeJSON(t, w, map[string]any{"code": 0, "expire": 7200, "tenant_access_token": "test-token"})
		case r.Method == http.MethodPut && r.URL.Path == "/open-apis/cardkit/v1/cards/card_test":
			var request struct {
				Sequence int
				Card     struct{ Data string }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			seq = append(seq, request.Sequence)
			cards = append(cards, request.Card.Data)
			first := len(cards) == 1
			mu.Unlock()
			if first {
				writeJSON(t, w, map[string]any{"code": 100290, "msg": invalidMentionMessage})
				return
			}
			writeJSON(t, w, map[string]any{"code": 0})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := &Platform{
		useInteractiveCard: true,
		client:             lark.NewClient("cli_test_invalid_card_mention", "secret", lark.WithOpenBaseUrl(srv.URL), lark.WithHttpClient(srv.Client())),
	}
	h := &feishuPreviewHandle{cardID: "card_test"}
	raw := `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"结束：<at id=ou_bad></at> / <at id=ou_good></at>"}]}}`
	if err := p.UpdateMessage(context.Background(), h, raw); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(seq, []int{1, 2}) {
		t.Fatalf("sequences = %v", seq)
	}
	if cards[0] != raw || strings.Contains(cards[1], "ou_bad") || !strings.Contains(cards[1], "ou_good") || !strings.Contains(cards[1], "结束") {
		t.Fatalf("unexpected card payloads: %v", cards)
	}
}

func TestReplyRetriesInvalidMentionInThread(t *testing.T) {
	var mu sync.Mutex
	var cards []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal":
			writeJSON(t, w, map[string]any{"code": 0, "expire": 7200, "tenant_access_token": "test-token"})
		case r.Method == http.MethodPost && r.URL.Path == "/open-apis/im/v1/messages/om_trigger/reply":
			var req struct {
				MsgType string `json:"msg_type"`
				Content string `json:"content"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.MsgType != "interactive" {
				t.Errorf("unexpected reply: %+v, %v", req, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			mu.Lock()
			cards = append(cards, req.Content)
			first := len(cards) == 1
			mu.Unlock()
			if first {
				w.WriteHeader(http.StatusBadRequest)
				writeJSON(t, w, map[string]any{"code": 230099, "msg": "ext=ErrCode: 100290; ErrMsg: " + invalidMentionMessage})
				return
			}
			writeJSON(t, w, map[string]any{"code": 0})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := &Platform{
		client: lark.NewClient("cli_test_invalid_mention_reply", "secret", lark.WithOpenBaseUrl(srv.URL), lark.WithHttpClient(srv.Client())),
	}
	raw := `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"结论：<at id=ou_bad></at> / <at id=ou_good></at>"}]}}`
	if err := p.Reply(context.Background(), replyContext{chatID: "oc_chat", messageID: "om_trigger"}, raw); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(cards) != 2 || cards[0] != raw || strings.Contains(cards[1], "ou_bad") || !strings.Contains(cards[1], "ou_good") || !strings.Contains(cards[1], "结论") {
		t.Fatalf("unexpected card payloads: %v", cards)
	}
}
