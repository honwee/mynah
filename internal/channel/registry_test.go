package channel

import (
	"encoding/json"
	"testing"

	"mynah/internal/session"
)

func mustBundle(t *testing.T, r *Registry, ch Channel) *session.ClientBundle {
	t.Helper()
	b, err := r.Bundle(t.Context(), &ch)
	if err != nil {
		t.Fatalf("Bundle(channel %d, version %d): %v", ch.ID, ch.Version, err)
	}
	return b
}

func TestBundleCacheInvalidation(t *testing.T) {
	r := &Registry{cache: make(map[int64]cachedBundle)}
	ch := Channel{ID: 1, Version: 1, Snapshot: Snapshot{Greeting: "original"}}
	other := Channel{ID: 2, Version: 1}
	first := mustBundle(t, r, ch)
	unaffected := mustBundle(t, r, other)

	ch.Snapshot.Greeting = "changed"
	if got := mustBundle(t, r, ch); got != first || got.Greeting != "original" {
		t.Fatal("same version did not reuse the frozen bundle")
	}

	r.Invalidate(ch.ID)
	rebuilt := mustBundle(t, r, ch)
	if rebuilt == first {
		t.Fatal("invalidation reused the old bundle")
	}
	if rebuilt.Greeting != "changed" || first.Greeting != "original" {
		t.Errorf("after invalidation: rebuilt greeting=%q, original greeting=%q", rebuilt.Greeting, first.Greeting)
	}
	if mustBundle(t, r, other) != unaffected {
		t.Error("invalidation evicted another channel's bundle")
	}
}

func TestBundleRepublishChangesAvatarEngine(t *testing.T) {
	r := &Registry{cache: make(map[int64]cachedBundle)}
	ch := Channel{ID: 1, Version: 1, Snapshot: Snapshot{Avatar: "f"}}
	first := mustBundle(t, r, ch)

	ch.Version++
	ch.Snapshot.Avatar = "default" // The default avatar must clear the FlashHead binding.
	next := mustBundle(t, r, ch)
	if next == first || next.Avatar != "default" || next.Engine != "" {
		t.Errorf("republished bundle: avatar=%q engine=%q", next.Avatar, next.Engine)
	}
	if first.Avatar != "f" || first.Engine != "flashhead" {
		t.Errorf("original bundle: avatar=%q engine=%q", first.Avatar, first.Engine)
	}
}

func TestBundleFrozenMedia(t *testing.T) {
	r := &Registry{cache: make(map[int64]cachedBundle)}
	for i, tc := range []struct {
		raw            string
		audioOnly      bool
		avatar, engine string
	}{
		{`{"avatar":"f"}`, false, "f", "flashhead"},
		{`{"avatar":"f","audio_only":false}`, false, "f", "flashhead"},
		{`{"avatar":"f","audio_only":true}`, true, "", ""},
	} {
		ch := Channel{ID: int64(i + 1), Version: 1}
		if err := json.Unmarshal([]byte(tc.raw), &ch.Snapshot); err != nil {
			t.Fatal(err)
		}
		b := mustBundle(t, r, ch)
		if b.AudioOnly != tc.audioOnly || b.Avatar != tc.avatar || b.Engine != tc.engine {
			t.Errorf("%s: audio_only=%v avatar=%q engine=%q", tc.raw, b.AudioOnly, b.Avatar, b.Engine)
		}
		ch.Version++
		ch.Snapshot.Greeting = "updated"
		next := mustBundle(t, r, ch)
		if next.AudioOnly != tc.audioOnly || next.Greeting != "updated" || b.Greeting != "" {
			t.Errorf("%s: version change lost media mode or changed the old bundle", tc.raw)
		}
	}
}
