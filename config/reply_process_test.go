package config

import "testing"

func TestEffectiveFoldReplyProcess(t *testing.T) {
	cfg := &Config{}
	project := &ProjectConfig{Display: &DisplayConfig{}}
	on, off := true, false
	if EffectiveFoldReplyProcess(cfg, project) {
		t.Fatal("default should be off")
	}
	cfg.Display.FoldReplyProcess = &on
	if !EffectiveFoldReplyProcess(cfg, project) {
		t.Fatal("expected global default")
	}
	project.Display.FoldReplyProcess = &off
	if EffectiveFoldReplyProcess(cfg, project) {
		t.Fatal("explicit project false did not override global true")
	}
	cfg.Display.FoldReplyProcess = nil
	project.Display.FoldReplyProcess = &on
	if !EffectiveFoldReplyProcess(cfg, project) || EffectiveFoldReplyProcess(cfg, nil) {
		t.Fatal("project setting leaked")
	}
}
