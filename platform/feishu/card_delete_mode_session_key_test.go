package feishu

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
	callback "github.com/larksuite/oapi-sdk-go/v3/event/dispatcher/callback"
)

// The checker form bypasses the ordinary CardActions renderer; every raw
// submit/cancel/page button must still carry the actual originating session.
func TestDeleteModeCheckerFormButtonsCarryOriginSessionKey(t *testing.T) {
	const key = "feishu:oc_test_chat:user:ou_owner"
	card := core.NewCard().
		Title("Delete sessions", "red").
		ListItemBtn("◻ Session one", "Select", "default", "act:/delete-mode toggle sess-1").
		Buttons(core.DangerBtn("Delete", "act:/delete-mode confirm"), core.DefaultBtn("Cancel", "act:/delete-mode cancel")).
		Buttons(core.DefaultBtn("Next", "act:/delete-mode page 2")).
		Build()
	rendered := renderCardMap(card, key)
	wireJSON, err := json.Marshal(rendered)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(wireJSON, &wire); err != nil {
		t.Fatal(err)
	}
	found := make(map[string]bool)
	var check func(any)
	check = func(x any) {
		switch v := x.(type) {
		case map[string]any:
			if v["tag"] == "button" {
				raw, ok := v["value"].(map[string]any)
				if !ok || raw["session_key"] != key {
					t.Errorf("delete-mode button missing origin key: %#v", v)
				} else {
					if action, ok := raw["action"].(string); ok {
						found[action] = true
					}
				}
			}
			for _, child := range v {
				check(child)
			}
		case []any:
			for _, child := range v {
				check(child)
			}
		}
	}
	check(wire)
	for _, action := range []string{"act:/delete-mode form-submit", "act:/delete-mode cancel", "act:/delete-mode page 2"} {
		if !found[action] {
			t.Errorf("checker form missing keyed button %s", action)
		}
	}
}

func TestDeleteModeMissingOriginSessionKeyRejected(t *testing.T) {
	ip, msgCh := newAllowFromTestPlatform(t, "*")
	for _, action := range []string{"act:/delete-mode form-submit", "act:/delete-mode cancel", "act:/delete-mode submit"} {
		resp, err := ip.onCardAction(&callback.CardActionTriggerEvent{Event: &callback.CardActionTriggerRequest{
			Operator: &callback.Operator{OpenID: "ou_owner"},
			Action:   &callback.CallBackAction{Value: map[string]any{"action": action}},
			Context:  &callback.Context{OpenChatID: "oc_test_chat", OpenMessageID: "om_card"},
		}})
		if err != nil || resp == nil || resp.Toast == nil || resp.Card != nil {
			t.Fatalf("missing origin key for %s: resp=%#v, err=%v", action, resp, err)
		}
		if !strings.Contains(resp.Toast.Content, "过期") {
			t.Errorf("missing expired-card warning: %#v", resp.Toast)
		}
	}
	waitNoMessage(t, msgCh, 150000000, "unkeyed delete-mode callback")
}
