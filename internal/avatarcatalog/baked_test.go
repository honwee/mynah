package avatarcatalog

import "testing"

func withBakes(t *testing.T, list []Baked) {
	t.Helper()
	prev := BakedAvatars()
	SetBaked(list)
	t.Cleanup(func() { SetBaked(prev) })
}

// A baked avatar resolves to its DIRECTORY (what MuseTalk/wav2lipLS consume),
// while a built-in resolves to a portrait FILE (what FlashHead consumes). Both
// travel in cond_image, so the resolver has to keep them straight.
func TestResolveAnyHandlesBothShapes(t *testing.T) {
	withBakes(t, []Baked{
		{ID: "bake:leiya_mt", Name: "leiya_mt", Engine: "musetalk", Path: "/bakes/leiya_mt"},
	})

	if got := ResolveAny("bake:leiya_mt", "/assets"); got != "/bakes/leiya_mt" {
		t.Errorf("baked id resolved to %q, want the bake directory", got)
	}
	if got := ResolveAny("f", "/assets"); got != "/assets/mynah-f.jpg" {
		t.Errorf("builtin id resolved to %q, want the portrait file", got)
	}
}

// A catalog miss can still be resolved by a trained-avatar lookup. If no
// resolver supplies a path, session start must reject the selection.
func TestUnresolvedExplicitAvatar(t *testing.T) {
	withBakes(t, []Baked{{ID: "bake:incomplete", Name: "incomplete", Engine: "musetalk"}})
	for _, id := range []string{"bake:missing", "bake:incomplete", "unknown", "trained:42"} {
		source := ResolveAny(id, "/assets")
		if source != "" {
			t.Errorf("ResolveAny(%q) = %q, want empty", id, source)
		}
		if err := ValidateResolution(id, source); err == nil {
			t.Errorf("accepted unresolved avatar %q", id)
		}
	}
}

func TestValidateResolution(t *testing.T) {
	for _, tc := range []struct{ id, source string }{
		{"", ""},
		{"  ", ""},
		{" default ", ""},
		{"default", "/assets/mynah-default.jpg"},
		{"f", "/assets/mynah-f.jpg"},
		{"bake:known", "/bakes/known"},
		{"trained:42", "/trained/42.jpg"},
	} {
		if err := ValidateResolution(tc.id, tc.source); err != nil {
			t.Errorf("ValidateResolution(%q, %q): %v", tc.id, tc.source, err)
		}
	}
	if err := ValidateResolution("f", "  "); err == nil {
		t.Error("accepted a blank portrait path for an explicit avatar")
	}
}

// Engine binding is DERIVED from the avatar: a MuseTalk bake cannot be drawn by
// FlashHead, so the appearance determines the engine. Deliberately-chosen
// built-in portraits are attributed too (they are single JPEGs = FlashHead
// material); only "default" and unknown ids stay unbound.
func TestEngineForDerivesFromBake(t *testing.T) {
	withBakes(t, []Baked{
		{ID: "bake:leiya_mt", Name: "leiya_mt", Engine: "musetalk", Path: "/bakes/leiya_mt"},
		{ID: "bake:portrait_fh", Name: "portrait_fh", Engine: "flashhead", Path: "/bakes/p"},
	})

	if got := EngineFor("bake:leiya_mt"); got != "musetalk" {
		t.Errorf("EngineFor(bake:leiya_mt) = %q, want musetalk", got)
	}
	if got := EngineFor("bake:portrait_fh"); got != "flashhead" {
		t.Errorf("EngineFor(bake:portrait_fh) = %q, want flashhead", got)
	}
	// A built-in portrait is FlashHead material. Unattributed, a mixed pool
	// would hand it to MuseTalk, which keeps its own face instead of failing —
	// the visitor silently meets the wrong person.
	if got := EngineFor("f"); got != "flashhead" {
		t.Errorf("EngineFor(f) = %q, want flashhead", got)
	}
	// "default" is the shipped fallback for config.avatar.current, i.e. "whatever
	// this worker boots with" rather than a choice. Binding it would refuse every
	// session on a musetalk-only deployment that never picked a face.
	if got := EngineFor("default"); got != "" {
		t.Errorf("EngineFor(default) = %q, want empty (must not constrain the shipped fallback)", got)
	}
	if got := EngineFor("nope"); got != "" {
		t.Errorf("EngineFor(unknown) = %q, want empty", got)
	}
	if got := EngineFor(""); got != "" {
		t.Errorf("EngineFor(empty) = %q, want empty", got)
	}
}
