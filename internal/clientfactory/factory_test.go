package clientfactory

import (
	"testing"
	"time"

	"mynah/internal/config"
	"mynah/internal/session"
)

func TestBuildTTSSpeed(t *testing.T) {
	for _, tc := range []struct{ speed, want float64 }{
		{0, 1}, // snapshots saved before speed was configurable
		{0.25, 0.5},
		{0.5, 0.5},
		{1.25, 1.25},
		{2, 2},
		{3, 2},
	} {
		got := BuildTTS(config.TTS{Speed: tc.speed})
		if got.Speed != tc.want {
			t.Errorf("speed %g produced %g, want %g", tc.speed, got.Speed, tc.want)
		}
	}
}

func TestBuildFreezesBrainAndPersona(t *testing.T) {
	cfg := config.Config{
		Brain: config.Brain{Mode: "qwen", Model: "realtime", Voice: "guide"},
		LLM:   config.LLM{SystemPrompt: "Give short answers"},
		TTS:   config.TTS{Voice: "narrator", Instructions: "Speak softly"},
	}
	bundle, err := Build(cfg, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Brain.Mode = "local"
	cfg.LLM.SystemPrompt = "Give detailed answers"
	next, err := Build(cfg, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	want := session.BrainConfig{Mode: "qwen", Model: "realtime", Voice: "guide", Instructions: "Give short answers"}
	if bundle.Brain == nil || *bundle.Brain != want {
		t.Errorf("published brain = %+v, want %+v", bundle.Brain, want)
	}
	if next.Brain == nil || next.Brain.Mode != "local" || next.Brain.Instructions != cfg.LLM.SystemPrompt {
		t.Errorf("updated brain = %+v", next.Brain)
	}
}

func TestBuildLegacySnapshot(t *testing.T) {
	// The published voice and its seed still apply without a voice_seeds map or brain group.
	voice := config.TTS{Voice: "narrator", Seed: 42, Instructions: "Speak softly"}
	bundle, err := Build(config.Config{TTS: voice}, Deps{})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Brain != nil {
		t.Errorf("snapshot without brain mode should inherit the live brain, got %+v", bundle.Brain)
	}
	got := bundle.TTS
	if got == nil || got.Voice != voice.Voice || got.Seed != voice.Seed || got.Instructions != voice.Instructions {
		t.Errorf("published TTS = %+v, want settings %+v", got, voice)
	}
}

func TestBuildTTSUnseededVoice(t *testing.T) {
	// A seed saved for another voice must not pin the selected voice.
	got := BuildTTS(config.TTS{Voice: "guide", VoiceSeeds: map[string]int{"narrator": 42}})
	if got.Voice != "guide" || got.Seed != 0 {
		t.Errorf("voice=%q seed=%d, want an unseeded guide", got.Voice, got.Seed)
	}
}

func TestBuildRAGWithoutDB(t *testing.T) {
	cfg := config.RAG{Enabled: true, TopK: 3, Threshold: 0.75, TimeoutMS: 250, RerankCandidates: 8}
	retriever, opts := BuildRAG(nil, cfg)
	want := session.RAGOptions{Enabled: false, TopK: 3, Threshold: 0.75, Timeout: 250 * time.Millisecond, Candidates: 8}
	if retriever != nil || opts != want {
		t.Errorf("without DB got (%T, %+v), want (nil, %+v)", retriever, opts, want)
	}
}
