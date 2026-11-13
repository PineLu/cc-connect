package acp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestGenericACPModelCatalogAndHumanReadableFooter(t *testing.T) {
	agent := &Agent{modelExtension: "generic"}
	s, _, _ := newTestSession(t, agent)
	s.absorbModel(&acpModelBlock{
		CurrentModelID: "qfmodel",
		AvailableModels: []acpModelInfo{
			{ID: "qfmodel", Name: "Qwen3.8-Flash", Description: "0.00x Credit"},
			{ID: "dfmodel", Name: "DeepSeek-Flash", Description: "0.00x Credit"},
		},
	})
	if got := s.GetModel(); got != "Qwen3.8-Flash" {
		t.Fatalf("display model = %q", got)
	}
	details := s.SessionModelDetails()
	if len(details) != 2 || details[0].Name != "qfmodel" || details[0].DisplayName != "Qwen3.8-Flash" || !details[0].Current {
		t.Fatalf("session catalog = %+v", details)
	}
	agentList := agent.ListModelsDetail(s.ctx)
	if len(agentList) != 2 || agentList[1].Name != "dfmodel" {
		t.Fatalf("agent discovery = %+v", agentList)
	}
	details[0].Name = "evil"
	if s.SessionModelDetails()[0].Name != "qfmodel" {
		t.Fatal("session catalog returned mutable alias")
	}
	hermes := &Agent{modelExtension: "hermes"}
	if !hermes.UsesSessionModelSwitch() { /* must stay false */
	} else {
		t.Fatal("hermes must retain native model command")
	}
	if !agent.UsesSessionModelSwitch() {
		t.Fatal("generic ACP session model capability missing")
	}
}

func TestGenericACPSessionSetModel_UsesRawIDAndUpdatesAfterSuccess(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	s, wResp, rReq := newTestSession(t, a)
	s.absorbModel(&acpModelBlock{
		CurrentModelID: "qfmodel",
		AvailableModels: []acpModelInfo{
			{ID: "qfmodel", Name: "Qwen3.8-Flash"},
			{ID: "dfmodel", Name: "DeepSeek-Flash"},
		},
	})
	if err := s.SwitchSessionModel("DeepSeek-Flash"); err == nil {
		t.Fatal("display name must not be sent as modelId")
	}
	if s.GetModel() != "Qwen3.8-Flash" {
		t.Fatal("failed validation changed model")
	}
	request := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(rReq)
		for scan.Scan() {
			var env struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
				Params struct {
					SessionID string `json:"sessionId"`
					ModelID   string `json:"modelId"`
				} `json:"params"`
			}
			if json.Unmarshal(scan.Bytes(), &env) != nil {
				continue
			}
			request <- env.Method + "|" + env.Params.SessionID + "|" + env.Params.ModelID
			_, _ = fmt.Fprintf(wResp, `{"jsonrpc":"2.0","id":%s,"result":{}}`+"\n", env.ID)
			return
		}
	}()
	if err := s.SwitchSessionModel("dfmodel"); err != nil {
		t.Fatal(err)
	}
	if got := <-request; got != "session/set_model|test-session-id|dfmodel" {
		t.Fatalf("RPC = %q", got)
	}
	if got := s.GetModel(); got != "DeepSeek-Flash" {
		t.Fatalf("after switch = %q", got)
	}
	if got := s.SessionModelDetails(); !got[1].Current || got[0].Current {
		t.Fatalf("current after switch %+v", got)
	}
}

func TestGenericACPSessionSetModel_RPCFailureKeepsOldModel(t *testing.T) {
	s, wResp, rReq := newTestSession(t, nil)
	s.absorbModel(&acpModelBlock{CurrentModelID: "a", AvailableModels: []acpModelInfo{{ID: "a"}, {ID: "b"}}})
	go func() {
		scan := bufio.NewScanner(rReq)
		if scan.Scan() {
			var env struct {
				ID json.RawMessage `json:"id"`
			}
			_ = json.Unmarshal(scan.Bytes(), &env)
			_, _ = fmt.Fprintf(wResp, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"unsupported"}}`+"\n", env.ID)
		}
	}()
	err := s.SwitchSessionModel("b")
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("RPC should fail: %v", err)
	}
	if s.GetModel() != "a" {
		t.Fatal("model must remain unchanged after failed RPC")
	}
}

func TestACPAdvertisedCompactAvailability(t *testing.T) {
	generic := &Agent{modelExtension: "generic"}
	s, _, _ := newTestSession(t, generic)
	if got := generic.CompressCommand(); got != "" {
		t.Fatalf("unadvertised command=%q", got)
	}
	s.maybeAbsorbAvailableCommands([]byte(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"context"},{"name":"compact"}]}}`))
	if got := s.NativeCompressCommand(); got != "/compact" {
		t.Fatalf("advertised command=%q", got)
	}
	s.maybeAbsorbAvailableCommands([]byte(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"context"}]}}`))
	if got := s.NativeCompressCommand(); got != "" {
		t.Fatalf("removed command still enabled=%q", got)
	}
	// Native Hermes config remains authoritative; no automatic assumptions.
	hermes := &Agent{modelExtension: "hermes", compressCommand: "/compress"}
	hermesSession, _, _ := newTestSession(t, hermes)
	hermesSession.maybeAbsorbAvailableCommands([]byte(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact"}]}}`))
	if got := hermes.CompressCommand(); got != "/compress" {
		t.Fatalf("hermes command changed=%q", got)
	}
	custom := &Agent{modelExtension: "generic", compressCommand: "/summarize"}
	customSession, _, _ := newTestSession(t, custom)
	customSession.maybeAbsorbAvailableCommands([]byte(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact"}]}}`))
	if got := custom.CompressCommand(); got != "/summarize" {
		t.Fatalf("explicit command overwritten=%q", got)
	}
}

func TestACPAvailableCommandsAreIsolatedPerSession(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	one, _, _ := newTestSession(t, a)
	two, _, _ := newTestSession(t, a)
	one.maybeAbsorbAvailableCommands([]byte(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"compact"}]}}`))
	two.maybeAbsorbAvailableCommands([]byte(`{"update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"context"}]}}`))
	if one.NativeCompressCommand() != "/compact" {
		t.Fatal("session one lost compact capability")
	}
	if two.NativeCompressCommand() != "" {
		t.Fatal("session two inherited compact from session one")
	}
}

func TestGenericACPExplicitEmptyModelListRevokesChoices(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	s, _, _ := newTestSession(t, a)
	s.absorbModel(&acpModelBlock{CurrentModelID: "old", AvailableModels: []acpModelInfo{{ID: "old", Name: "Old"}}})
	s.maybeAbsorbModelUpdate([]byte(`{"update":{"sessionUpdate":"available_models_update","availableModels":[]}}`))
	if got := s.SessionModelDetails(); len(got) != 0 {
		t.Fatalf("session retained withdrawn models: %+v", got)
	}
	if got := a.ListModelsDetail(s.ctx); len(got) != 0 {
		t.Fatalf("agent retained withdrawn models: %+v", got)
	}
	if got := a.AvailableModels(s.ctx); len(got) != 0 {
		t.Fatalf("agent retained withdrawn model options: %+v", got)
	}
}

func TestGenericACPModelCurrentNotification(t *testing.T) {
	s, _, _ := newTestSession(t, nil)
	s.absorbModel(&acpModelBlock{CurrentModelID: "qfmodel", AvailableModels: []acpModelInfo{{ID: "qfmodel", Name: "Qwen3.8-Flash"}, {ID: "dfmodel", Name: "DeepSeek-Flash"}}})
	s.maybeAbsorbModelUpdate([]byte(`{"update":{"sessionUpdate":"current_model_update","currentModelId":"dfmodel"}}`))
	if s.GetModel() != "DeepSeek-Flash" {
		t.Fatalf("notification current model=%q", s.GetModel())
	}
}

func TestGenericACPCurrentModelUpdateRefreshesPickerSelection(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	s, _, _ := newTestSession(t, a)
	s.absorbModel(&acpModelBlock{CurrentModelID: "auto", AvailableModels: []acpModelInfo{
		{ID: "auto", Name: "Auto (default)"}, {ID: "dfmodel", Name: "DeepSeek-Flash"},
	}})
	s.maybeAbsorbModelUpdate([]byte(`{"update":{"sessionUpdate":"current_model_update","currentModelId":"dfmodel"}}`))
	details := a.ListModelsDetail(s.ctx)
	if len(details) != 2 || details[0].Current || !details[1].Current {
		t.Fatalf("agent picker still marks old model after update: %+v", details)
	}
	if options := a.AvailableModels(s.ctx); len(options) != 2 {
		t.Fatalf("current-only update erased model options: %+v", options)
	}
}

var _ core.LiveSessionModelSwitcher = (*acpSession)(nil)
var _ core.SessionModelSwitchAgent = (*Agent)(nil)

// Modern ACP configOptions-only servers must be usable through the same
// session-scoped /model picker as legacy models + session/set_model backends.
func TestACPConfigOptionsModelPickerAndSwitchProtocol(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	s, wResp, rReq := newTestSession(t, a)
	var option acpConfigOption
	if err := json.Unmarshal([]byte(`{
        "id":"model",
        "currentValue":"config-a",
        "options":[
            {"value":"config-a","name":"Alpha","description":"fast"},
            {"value":"config-b","name":"Beta","description":"deep"}
        ]
    }`), &option); err != nil {
		t.Fatal(err)
	}
	s.absorbConfigOptions([]acpConfigOption{option})
	details := s.SessionModelDetails()
	if len(details) != 2 || details[0].Name != "config-a" ||
		details[0].DisplayName != "Alpha" || !details[0].Current {
		t.Fatalf("session catalog = %+v", details)
	}
	if agentModels := a.ListModelsDetail(s.ctx); len(agentModels) != 2 ||
		agentModels[1].Name != "config-b" {
		t.Fatalf("agent catalog = %+v", agentModels)
	}
	if err := s.SwitchSessionModel("Beta"); err == nil {
		t.Fatal("display label must not be sent as an ACP wire model ID")
	}

	gotRequest := make(chan string, 1)
	go func() {
		scan := bufio.NewScanner(rReq)
		if !scan.Scan() {
			return
		}
		var env struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			} `json:"params"`
		}
		if json.Unmarshal(scan.Bytes(), &env) != nil {
			return
		}
		gotRequest <- env.Method + "|" + env.Params.SessionID + "|" + env.Params.ConfigID + "|" + env.Params.Value
		_, _ = fmt.Fprintf(wResp, `{"jsonrpc":"2.0","id":%s,"result":{}}`+"\n", env.ID)
	}()
	if err := s.SwitchSessionModel("config-b"); err != nil {
		t.Fatal(err)
	}
	if got := <-gotRequest; got != "session/set_config_option|test-session-id|model|config-b" {
		t.Fatalf("unexpected model switch RPC: %q", got)
	}
	if got := s.GetModel(); got != "Beta" {
		t.Fatalf("active model label = %q, want Beta", got)
	}
	details = s.SessionModelDetails()
	if !details[1].Current || details[0].Current {
		t.Fatalf("model switch did not update current session: %+v", details)
	}
}

func TestACPConfigOptionsNonStringValuesDoNotBlockSessionNew(t *testing.T) {
	// Hermes may return boolean configuration settings alongside the model
	// selector. They must not make the entire session/new response invalid.
	var result struct {
		SessionID     string            `json:"sessionId"`
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	response := `{
		"sessionId":"hermes-session",
		"configOptions":[
			{"id":"auto_approve","type":"boolean","currentValue":true},
			{"id":"verbosity","type":"select","currentValue":false,"options":[{"value":false,"name":"Off"}]},
			{"id":"model","type":"select","currentValue":"model-a","options":[{"value":"model-a","name":"Model A"}]}
		]
	}`
	if err := json.Unmarshal([]byte(response), &result); err != nil {
		t.Fatalf("session/new with non-string config option: %v", err)
	}
	if result.SessionID != "hermes-session" {
		t.Fatalf("session ID = %q", result.SessionID)
	}
	s, _, _ := newTestSession(t, &Agent{modelExtension: "generic"})
	s.absorbConfigOptions(result.ConfigOptions)
	if got := s.SessionModelDetails(); len(got) != 1 || got[0].Name != "model-a" || !got[0].Current {
		t.Fatalf("model selector lost after mixed options: %+v", got)
	}
}

func TestACPConfigOptionCurrentOnlyUpdatePreservesCatalog(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	s, _, _ := newTestSession(t, a)
	var initial acpConfigOption
	if err := json.Unmarshal([]byte(`{"id":"model","currentValue":"auto","options":[{"value":"auto","name":"Auto (default)"},{"value":"dfmodel","name":"DeepSeek-Flash"}]}`), &initial); err != nil {
		t.Fatal(err)
	}
	s.absorbConfigOptions([]acpConfigOption{initial})
	s.maybeAbsorbConfigOptionUpdate([]byte(`{"update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","currentValue":"dfmodel"}]}}`))
	if got := s.GetModel(); got != "DeepSeek-Flash" {
		t.Fatalf("session model = %q", got)
	}
	if choices := s.SessionModelDetails(); len(choices) != 2 || choices[0].Current || !choices[1].Current {
		t.Fatalf("session picker = %+v", choices)
	}
	if choices := a.ListModelsDetail(s.ctx); len(choices) != 2 || choices[0].Current || !choices[1].Current {
		t.Fatalf("agent picker = %+v", choices)
	}
	if choices := a.AvailableModels(s.ctx); len(choices) != 2 {
		t.Fatalf("model catalog was lost: %+v", choices)
	}
}

func TestHandshake_NewUsesQoderAdvertisedCLIDefault(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	s, wResp, rReq := newTestSession(t, a)
	go func() {
		sc := bufio.NewScanner(rReq)
		for sc.Scan() {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				continue
			}
			switch req.Method {
			case "initialize":
				_, _ = fmt.Fprintf(wResp, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":1}}`+"\n", req.ID)
			case "session/new":
				_, _ = fmt.Fprintf(wResp, `{"jsonrpc":"2.0","id":%s,"result":{"sessionId":"qoder-new","models":{"currentModelId":"dfmodel","availableModels":[{"modelId":"auto","name":"Auto (default)"},{"modelId":"dfmodel","name":"DeepSeek-Flash"}]},"configOptions":[{"id":"model","currentValue":"dfmodel","options":[{"value":"auto","name":"Auto (default)"},{"value":"dfmodel","name":"DeepSeek-Flash"}]}]}}`+"\n", req.ID)
			}
		}
	}()
	if err := s.handshake("", ""); err != nil {
		t.Fatal(err)
	}
	a.reportActiveSession(s)
	if got := s.GetModel(); got != "DeepSeek-Flash" {
		t.Fatalf("new session model = %q, want CLI-advertised DeepSeek-Flash", got)
	}
	if got := a.GetModel(); got != "dfmodel" {
		t.Fatalf("agent model = %q, want dfmodel", got)
	}
	models := s.SessionModelDetails()
	if len(models) != 2 || models[0].Current || !models[1].Current {
		t.Fatalf("incorrect selected model in catalog: %+v", models)
	}
}
