package control

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"mynah/internal/channel"
)

// Read the snapshot and its allocation together. The enabled edit paths guard
// their UPDATE with all three values so a concurrent save cannot invalidate
// the quota decision or overwrite a newer snapshot. No connection is held
// while resolving trained avatars or querying pool demand.
type channelEditState struct {
	snap          channel.Snapshot
	version       int
	enabled       bool
	maxConcurrent int
}

func (s *Server) readChannelEdit(w http.ResponseWriter, r *http.Request, id int64) *channelEditState {
	var cur channelEditState
	var raw []byte
	var err error
	if s.deps.AllowChannelAvatarEdit {
		err = s.deps.DB.Pool.QueryRow(r.Context(),
			`SELECT config, version, enabled, max_concurrent FROM channels WHERE id = $1`, id).
			Scan(&raw, &cur.version, &cur.enabled, &cur.maxConcurrent)
	} else {
		// Legacy republish reads concurrency separately, only on avatar changes.
		err = s.deps.DB.Pool.QueryRow(r.Context(),
			`SELECT config FROM channels WHERE id = $1`, id).Scan(&raw)
	}
	if err == pgx.ErrNoRows {
		fail(w, http.StatusNotFound, "channel not found")
		return nil
	}
	if err != nil {
		logErr("channel edit read", err)
		fail(w, http.StatusInternalServerError, "query failed")
		return nil
	}
	if json.Unmarshal(raw, &cur.snap) != nil {
		fail(w, http.StatusInternalServerError, "invalid channel snapshot")
		return nil
	}
	return &cur
}

// A move between engines must fit even at reduced concurrency. Only a
// non-increasing allocation on the same engine can keep its existing slots.
func (s *Server) needsChannelQuota(cur, next channelEditState) bool {
	if !next.enabled || next.snap.AudioOnly {
		return false
	}
	if !cur.enabled || next.maxConcurrent > cur.maxConcurrent {
		return true
	}
	return cur.snap.Avatar != next.snap.Avatar &&
		s.engineForChannel(cur.snap.Avatar) != s.engineForChannel(next.snap.Avatar)
}

// Preserve the local voice and seed for Qwen snapshots. A local voice edit
// also repairs a stale seed, even when the requested voice hasn't changed.
func (s *Server) patchChannelVoice(snap *channel.Snapshot, voice string) bool {
	if snap.Brain.Mode == "qwen" {
		changed := snap.Brain.Voice != voice
		snap.Brain.Voice = voice
		return changed
	}
	seed := s.deps.Config.Current().TTS.SeedFor(voice)
	changed := snap.TTS.Voice != voice || snap.TTS.Seed != seed
	snap.TTS.Voice, snap.TTS.Seed = voice, seed
	return changed
}

// Work on a copy. An unavailable old binding must not prevent unrelated edits.
// Clearing the binding defers global selection to session creation.
func (s *Server) proposeChannelPatch(cur channelEditState, req channelPatch) (channelEditState, error) {
	next := cur
	if req.Enabled != nil {
		next.enabled = *req.Enabled
	}
	if req.MaxConcurrent != nil {
		next.maxConcurrent = *req.MaxConcurrent
	}
	if req.Avatar != nil && !cur.snap.AudioOnly {
		id := strings.TrimSpace(*req.Avatar)
		if id != strings.TrimSpace(cur.snap.Avatar) {
			resolve := s.deps.ResolveAvatarSource
			if id != "" && (resolve == nil || strings.TrimSpace(resolve(id)) == "") {
				return cur, fmt.Errorf("cannot resolve avatar %q", id)
			}
			next.snap.Avatar = id
		}
	}
	changed := next.snap.Avatar != cur.snap.Avatar
	if req.Voice != nil && *req.Voice != "" && s.patchChannelVoice(&next.snap, *req.Voice) {
		changed = true
	}
	if changed {
		next.version++
	}
	return next, nil
}

func (s *Server) checkChannelEditQuota(w http.ResponseWriter, r *http.Request, id int64, cur, next channelEditState) bool {
	if s.needsChannelQuota(cur, next) {
		if msg := s.checkConcurrencyQuota(r.Context(), id, next.maxConcurrent, next.snap.Avatar); msg != "" {
			fail(w, http.StatusConflict, msg)
			return false
		}
	}
	return true
}

// Merge only the changed keys. A full re-encode of the snapshot (or even
// its TTS/brain object) would discard fields unknown to this build.
func (cur channelEditState) voicePatch(next channelEditState) (string, map[string]any) {
	if next.snap.Brain.Voice != cur.snap.Brain.Voice {
		return "brain", map[string]any{"voice": next.snap.Brain.Voice}
	}
	if next.snap.TTS.Voice != cur.snap.TTS.Voice || next.snap.TTS.Seed != cur.snap.TTS.Seed {
		return "tts", map[string]any{"voice": next.snap.TTS.Voice, "seed": next.snap.TTS.Seed}
	}
	return "", nil
}
