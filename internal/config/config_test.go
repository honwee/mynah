package config

import (
	"encoding/json"
	"testing"
)

func TestConfigLayerPrecedence(t *testing.T) {
	flags := make(map[string]json.RawMessage)
	FlagLayer(flags, "brain", map[string]string{"mode": "qwen", "model": "flag-model"})
	manager, err := NewManager(t.Context(), nil, flags)
	if err != nil {
		t.Fatal(err)
	}
	cfg := manager.Current()
	if cfg.Brain.Mode != "qwen" || cfg.Brain.Model != "flag-model" {
		t.Fatalf("flag overrides missing: %+v", cfg.Brain)
	}

	// Apply the same partial JSON rows that the manager reads from settings.
	rows := map[string]json.RawMessage{
		"brain":    json.RawMessage(`{"mode":"local","obsolete_field":true}`),
		"llm":      json.RawMessage(`{"stream":false}`),
		"internal": json.RawMessage(`{"voice":"unrelated"}`),
	}
	if err := applyLayer(&cfg, rows); err != nil {
		t.Fatal(err)
	}
	want := Defaults().Brain
	want.Mode = "local"
	want.Model = "flag-model"
	if cfg.Brain != want {
		t.Errorf("merged brain = %+v, want %+v", cfg.Brain, want)
	}
	if cfg.LLM.StreamOn() {
		t.Error("explicit false did not disable default streaming")
	}
}

func TestAdaptionModelLayers(t *testing.T) {
	t.Setenv("ADAPTION_API_KEY", t.Name())
	if err := Validate("llm", []byte(`{"provider":"adaption","max_tokens":2048}`)); err != nil {
		t.Fatal(err)
	}
	localModel := Defaults().LLM.Model
	for _, tc := range []struct {
		name, flags, settings, want string
	}{
		{"provider only", `{}`, `{"provider":"adaption"}`, "glm-5.3-flash"},
		{"explicit flag", `{"model":"custom"}`, `{"provider":"adaption"}`, "custom"},
		{"explicit local model", `{"model":"` + localModel + `"}`, `{"provider":"adaption"}`, localModel},
		{"settings win", `{"model":"custom"}`, `{"provider":"adaption","model":"other"}`, "other"},
		{"clear flag", `{"model":"custom"}`, `{"provider":"adaption","model":""}`, "glm-5.3-flash"},
		{"null keeps flag", `{"model":"custom"}`, `{"model":null}`, "custom"},
		{"legacy", `{}`, `{"stream":false}`, localModel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Defaults()
			flags := map[string]json.RawMessage{"llm": json.RawMessage(tc.flags)}
			settings := map[string]json.RawMessage{"llm": json.RawMessage(tc.settings)}
			if err := applyLayers(&cfg, flags, settings); err != nil {
				t.Fatal(err)
			}
			if cfg.LLM.Model != tc.want {
				t.Errorf("model = %q, want %q", cfg.LLM.Model, tc.want)
			}
			if cfg.LLM.Provider == "adaption" && cfg.LLM.BaseURL != "https://api.prod.adaptionlabs.ai/api/v1" {
				t.Error("missing default endpoint in the merged config")
			}
			if cfg.LLM.APIKey != "" {
				t.Error("environment fallback must not appear in the merged config")
			}
		})
	}
}

func TestValidatePartialUpdates(t *testing.T) {
	if err := Validate("brain", []byte(`{"mode":"local"}`)); err != nil {
		t.Fatalf("valid partial update: %v", err)
	}
	for _, tc := range []struct{ group, body string }{
		{"brain", `{"mode":"local","obsolete_field":true}`},
		{"avatar", `{"mouth":{"gian":1.1}}`},
		{"internal", `{}`},
	} {
		if err := Validate(tc.group, []byte(tc.body)); err == nil {
			t.Errorf("accepted unknown group or field in %s %s", tc.group, tc.body)
		}
	}
}

func TestLegacyDefaults(t *testing.T) {
	var cfg Config
	if !cfg.LLM.StreamOn() {
		t.Error("missing stream toggle should enable streaming")
	}
	if got := cfg.TTS.SeedFor("guide"); got != 0 {
		t.Errorf("seed without voice_seeds = %d, want 0", got)
	}
	for _, tc := range []struct{ topK, want int }{{1, 12}, {4, 16}, {6, 20}} {
		if got := cfg.RAG.CandidateCount(tc.topK); got != tc.want {
			t.Errorf("auto candidate count for top_k=%d = %d, want %d", tc.topK, got, tc.want)
		}
	}
}

func TestSeedForUsesOnlyTheRequestedVoice(t *testing.T) {
	cfg := TTS{Voice: "default", Seed: 11, VoiceSeeds: map[string]int{"default": 11, "guide": 22}}
	if got := cfg.SeedFor("guide"); got != 22 {
		t.Errorf("guide seed = %d, want 22", got)
	}
	if got := cfg.SeedFor("new"); got != 0 {
		t.Errorf("unsaved voice seed = %d, want 0", got)
	}
}
