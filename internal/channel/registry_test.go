package channel

import (
	"encoding/json"
	"testing"
)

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
		b, err := r.Bundle(t.Context(), &ch)
		if err != nil {
			t.Fatal(err)
		}
		if b.AudioOnly != tc.audioOnly || b.Avatar != tc.avatar || b.Engine != tc.engine {
			t.Errorf("%s: audio_only=%v avatar=%q engine=%q", tc.raw, b.AudioOnly, b.Avatar, b.Engine)
		}
		ch.Version++
		ch.Snapshot.Greeting = "updated"
		next, err := r.Bundle(t.Context(), &ch)
		if err != nil {
			t.Fatal(err)
		}
		if next.AudioOnly != tc.audioOnly || next.Greeting != "updated" || b.Greeting != "" {
			t.Errorf("%s: version change lost media mode or changed the old bundle", tc.raw)
		}
	}
}
