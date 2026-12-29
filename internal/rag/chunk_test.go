package rag

import (
	"strings"
	"testing"
)

func TestChunkBoundaryOverlap(t *testing.T) {
	// The only sentence boundary is at rune 450 of 501.
	text := strings.Repeat("甲", 449) + "。" + strings.Repeat("乙", 51)
	runes := []rune(text)
	for _, tc := range []struct {
		overlap, firstEnd, secondStart int
	}{
		{451, 500, 49}, // cutting at the boundary would move backwards
		{450, 500, 50}, // cutting there would repeat the same chunk
		{449, 450, 1},  // even one rune of progress is enough
		{50, 450, 400}, // normal settings still prefer the boundary
	} {
		got := Chunk(text, 500, tc.overlap)
		if len(got) != 2 {
			t.Fatalf("overlap %d: got %d chunks, want 2", tc.overlap, len(got))
		}
		if got[0] != string(runes[:tc.firstEnd]) || got[1] != string(runes[tc.secondStart:]) {
			t.Errorf("overlap %d: want rune ranges [0:%d] and [%d:]", tc.overlap, tc.firstEnd, tc.secondStart)
		}
	}
}
