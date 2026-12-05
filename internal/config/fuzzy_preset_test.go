package config

import "testing"

func TestFuzzyPresetDefaultsAndNormalize(t *testing.T) {
	cfg := Default()
	if got := cfg.FuzzyPreset(); got != "south" {
		t.Fatalf("default preset = %q, want south", got)
	}
	if len(SouthFuzzyKeys()) != 8 || !cfg.FuzzyRules["f_h"] {
		t.Fatalf("south preset should enable 8 rules including f_h: %+v", cfg.FuzzyRules)
	}

	cfg.SetAllFuzzy(true)
	if got := cfg.FuzzyPreset(); got != "all" {
		t.Fatalf("all preset = %q, want all", got)
	}

	cfg.SetAllFuzzy(false)
	if got := cfg.FuzzyPreset(); got != "off" {
		t.Fatalf("off preset = %q, want off", got)
	}

	cfg = Default()
	cfg.FuzzyRules["r_l"] = true
	cfg.NormalizeFuzzyPreset()
	if got := cfg.FuzzyPreset(); got != "south" {
		t.Fatalf("normalized preset = %q, want south", got)
	}
	if cfg.FuzzyRules["r_l"] || !cfg.FuzzyRules["f_h"] {
		t.Fatalf("normalized rules should match south preset: %+v", cfg.FuzzyRules)
	}
}
