package acp

import (
	"context"
	"testing"

	"github.com/chenhg5/cc-connect/core"
)

func TestAgent_ModelSwitcherContracts(t *testing.T) {
	var _ core.ModelSwitcher = (*Agent)(nil)
}

func TestAgent_AvailableModels_DynamicTakesPriority(t *testing.T) {
	a := &Agent{}

	// Before any handshake there is nothing server-reported; empty is the
	// honest answer and lets callers fall back to their own defaults.
	if initial := a.AvailableModels(context.Background()); len(initial) != 0 {
		t.Fatalf("want empty pre-handshake, got %+v", initial)
	}

	// Session reports dynamic configOptions from server
	a.reportModels("kimi-code/k3", []core.ModelOption{
		{Name: "kimi-code/k3", Alias: "K3", Desc: "Dynamic K3"},
		{Name: "example/model-b", Alias: "Model B", Desc: "Dynamic Model B"},
	})

	dynamic := a.AvailableModels(context.Background())
	if len(dynamic) != 2 || dynamic[0].Name != "kimi-code/k3" {
		t.Fatalf("AvailableModels = %+v, want dynamic models", dynamic)
	}

	if got := a.GetModel(); got != "kimi-code/k3" {
		t.Fatalf("GetModel = %q, want kimi-code/k3", got)
	}

	a.SetModel("example/model-b")
	if got := a.GetModel(); got != "example/model-b" {
		t.Fatalf("GetModel after SetModel = %q, want example/model-b", got)
	}
}

// TestAgent_ModelOverrideSurvivesServerReport covers the /model switch flow:
// the engine closes the session on switch, and the next handshake's
// session/load reports the model persisted at creation time. That report
// must not revert the user's override.
func TestAgent_ModelOverrideSurvivesServerReport(t *testing.T) {
	a := &Agent{}

	a.SetModel("kimi-code/k3")

	// Next session handshake: server reports the stale persisted model.
	a.reportModels("example/model-b", []core.ModelOption{
		{Name: "example/model-b", Alias: "Model B"},
		{Name: "kimi-code/k3", Alias: "K3"},
	})

	if got := a.GetModel(); got != "kimi-code/k3" {
		t.Fatalf("GetModel after stale server report = %q, want override kimi-code/k3", got)
	}
	if a.modelOverride != "kimi-code/k3" {
		t.Fatalf("modelOverride = %q, want kimi-code/k3", a.modelOverride)
	}
	// The model list itself must still refresh from the server.
	if got := a.AvailableModels(context.Background()); len(got) != 2 {
		t.Fatalf("AvailableModels = %+v, want 2 server models", got)
	}
}

// A catalog is not a current-model announcement. QoderCN lists Auto first,
// even when its CLI default is a different model.
func TestAgent_UnknownCurrentModelDoesNotSelectFirstCatalogEntry(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	a.reportModels("", []core.ModelOption{
		{Name: "auto", Alias: "Auto (default)"},
		{Name: "dfmodel", Alias: "DeepSeek-Flash"},
	})
	if got := a.GetModel(); got != "" {
		t.Fatalf("unknown current model displayed as %q; catalog order is not selection", got)
	}
	if got := a.AvailableModels(context.Background()); len(got) != 2 {
		t.Fatalf("model catalog lost: %+v", got)
	}
}

func TestAgent_ResumedSessionWithoutModelClearsStaleDisplay(t *testing.T) {
	a := &Agent{modelExtension: "generic"}
	a.reportModels("auto", []core.ModelOption{
		{Name: "auto", Alias: "Auto (default)"},
		{Name: "dfmodel", Alias: "DeepSeek-Flash"},
	})
	s, _, _ := newTestSession(t, a)
	// Session/load may omit the optional models block. The model from a
	// previous session is not evidence of this session's selection.
	a.reportActiveSession(s)
	if got := a.GetModel(); got != "" {
		t.Fatalf("unknown resumed model displayed stale %q", got)
	}
	if got := a.AvailableModels(context.Background()); len(got) != 2 {
		t.Fatalf("model catalog lost: %+v", got)
	}
}
