package config

import "testing"

func TestEffectiveRichToolDisplay(t *testing.T) {
	cfg := &Config{}
	language, style, tools, thinking, result := EffectiveRichToolDisplay(cfg, nil)
	if language != "inherit" || style != "compact" || tools != 10 || thinking != 10 || result != nil {
		t.Fatal("incorrect defaults")
	}
	en, inherit, legacy := "en", "inherit", "legacy"
	twenty, one, zero := 20, 1, 0
	cfg.Display = DisplayConfig{ToolDisplayLanguage: &en, ToolMaxSteps: &twenty, ToolResultMaxLen: &zero}
	proj := &ProjectConfig{Display: &DisplayConfig{ToolDisplayLanguage: &inherit, ToolDisplayStyle: &legacy, ThinkingMaxSteps: &one}}
	language, style, tools, thinking, result = EffectiveRichToolDisplay(cfg, proj)
	if language != "inherit" || style != "legacy" || tools != 20 || thinking != 1 || result == nil || *result != 0 {
		t.Fatalf("incorrect overrides: %s %s %d %d %v", language, style, tools, thinking, result)
	}
	if err := validateDisplayConfig("display", proj.Display); err != nil {
		t.Fatal(err)
	}
	invalid, bad, tooMany := "auto", "detailed", 51
	for _, d := range []DisplayConfig{{ToolDisplayLanguage: &invalid}, {ToolDisplayStyle: &bad}, {ToolMaxSteps: &tooMany}, {ThinkingMaxSteps: &zero}} {
		if validateDisplayConfig("display", &d) == nil {
			t.Fatalf("accepted invalid configuration: %+v", d)
		}
	}
}

func TestSaveGlobalRichToolDisplay(t *testing.T) {
	path := writeConfigFixture(t, preservedSettingsFixture)
	patchConfigPath(t, path)
	lang, style := "en", "legacy"
	twenty, one, zero := 20, 1, 0
	if err := SaveGlobalSettings(GlobalSettingsUpdate{ToolDisplayLanguage: &lang, ToolDisplayStyle: &style, ToolMaxSteps: &twenty, ThinkingMaxSteps: &one, ToolResultMaxLen: &zero}); err != nil {
		t.Fatal(err)
	}
	got := GetGlobalSettings()
	if got["tool_display_language"] != "en" || got["tool_display_style"] != "legacy" || got["tool_max_steps"] != 20 || got["thinking_max_steps"] != 1 || got["tool_result_max_len"] != 0 {
		t.Fatalf("settings not persisted: %+v", got)
	}
	invalid := 51
	if err := SaveGlobalSettings(GlobalSettingsUpdate{ToolMaxSteps: &invalid}); err == nil {
		t.Fatal("invalid max accepted")
	}
	if got := GetGlobalSettings(); got["tool_max_steps"] != 20 {
		t.Fatal("invalid save mutated config")
	}
}
