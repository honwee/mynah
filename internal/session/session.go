// Package session ties together pion (rtc), the AvatarEngine gRPC stream, the
// media forwarders (mediaenc) and the TTS client into one live WebRTC session —
// replacing LiveTalking's Python RTCManager + HumanPlayer + omnitts in-session
// TTS. It also owns echo-mode turn orchestration (text -> TTS -> AudioChunk into
// the engine). Audio-only channels encode reply PCM directly in cored.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/webrtc/v4"

	"mynah/core"
	pbasr "mynah/gen/go/proto/asr/v1"
	pb "mynah/gen/go/proto/avatarengine/v1"
	"mynah/internal/asrclient"
	"mynah/internal/avatarcatalog"
	"mynah/internal/engineclient"
	"mynah/internal/instinct"
	"mynah/internal/llm"
	"mynah/internal/mediaenc"
	"mynah/internal/qwenrt"
	"mynah/internal/rtc"
	"mynah/internal/tts"
)

// ClientBundle is an optional per-session frozen client set. When a session
// carries one (channel-published visitor), it reads its own LLM/TTS/RAG instead
// of the manager's live globals — the published config snapshot stays in effect
// regardless of later config-center edits. nil bundle = use manager globals
// (default :8020 visitor + admin playground, zero behavior change).
type ClientBundle struct {
	LLM       core.ChatProvider
	TTS       *tts.Client
	Retriever core.Retriever
	Reranker  core.Reranker
	RAGOpts   RAGOptions
	Greeting  string // spoken once on connect; "" = no greeting
	AudioOnly bool   // trusted channel snapshot, never set by a visitor offer
	// Brain freezes the channel's brain selection at publish time. nil =
	// snapshot predates the brain group; the session inherits the live
	// console selection instead.
	Brain *BrainConfig
	// Engine binds this channel to one avatar engine ("musetalk" /
	// "flashhead" / ...). Empty = any engine, which is the pre-binding
	// behaviour and stays the default so existing channels are unaffected.
	//
	// Normally DERIVED from Avatar rather than configured: a baked avatar can
	// only be rendered by the engine it was baked for, so binding the
	// appearance implies binding the engine.
	Engine string
	// Avatar is the frozen appearance id ("bake:leiya_mt", "builtin:f", ...).
	// Sent to the worker as SessionSpec.cond_image at session start. Empty =
	// keep whatever the worker already has loaded.
	Avatar string
}

// BrainConfig is a frozen brain selection (config group "brain" + the persona
// prompt captured alongside it). Mode "qwen" routes chat turns to the Qwen
// realtime brain when credentials are available; anything else = local.
type BrainConfig struct {
	Mode         string
	Model        string
	Voice        string
	Instructions string
}

// Session is one browser <-> avatar connection.
type Session struct {
	ID     string
	peer   *rtc.Peer
	stream pb.AvatarEngine_SessionClient
	mgr    *Manager          // llm/tts looked up per turn (hot-swappable via config)
	asr    *asrclient.Client // nil = voice input unavailable

	ctx    context.Context
	cancel context.CancelFunc

	createdAt time.Time
	turns     atomic.Int64

	// Guarded by mgr.mu once published. Nil for playground and legacy sessions.
	tokenDigest *[sha256.Size]byte

	histMu  sync.Mutex
	history []llm.Message // chat history (user/assistant turns)

	encMu     sync.Mutex // protects the pair and prevents publication after teardown
	encClosed bool
	venc      *mediaenc.VideoEncoder
	aenc      *mediaenc.AudioEncoder

	replies *mediaenc.ReplyPacer // audio-only channel: no engine or video

	inst *instinct.Engine // nil = instinct layer off for this session

	idle       *mediaenc.IdleLoop // non-nil = idle-local mode
	idleSet    *AvatarIdle        // this avatar's idle+actions (nil = engine-driven idle)
	silencePkt []byte
	videoCodec string

	sendMu   sync.Mutex // serialize stream.Send (gRPC client streams are not concurrent-safe)
	speaking atomic.Bool
	lastKF   atomic.Int64 // unix nanos of the last viewer keyframe request we acted on

	// fsm mirrors the speaking/turn transitions into a 4-state view + typed
	// event stream (observability only; speaking stays the hot-path flag). See
	// state.go.
	fsm *convFSM
	// turn is the optional semantic turn-taking orchestrator (Phase 3). nil =
	// legacy "answer every utterance immediately" behavior. See turn.go.
	turn *turnOrchestrator

	// Browser-opened "chat" DataChannel: cored pushes subtitle/reply state
	// as {"status":"start|ing|end","text":...} JSON (LiveTalking protocol).
	dcMu sync.Mutex
	dc   *webrtc.DataChannel

	// tools holds the abilities the HOST PAGE declared over that DataChannel,
	// and the blocking calls currently out for execution. Empty (the default,
	// and every visitor page today) = chat turns take the plain no-tools path.
	// See abilities.go.
	tools *toolRegistry

	turnMu     sync.Mutex
	turnCancel context.CancelFunc // cancels the in-flight speak goroutine

	// per-turn latency instrumentation (wall-clock milestones)
	turnStart   atomic.Int64
	turnSpkSeen atomic.Bool

	// bundle is an optional per-session frozen client set (channel-published
	// visitor). nil = read the manager's live globals (default visitor +
	// playground). See llmClient/ttsClient/retrieverConf.
	bundle *ClientBundle
	// qwen is the lazy per-session Qwen realtime connection (only used when the
	// manager runs in qwen brain mode; see qwen.go).
	qwen qwenState
	// qwenCfg is this session's resolved brain selection, frozen at create:
	// non-nil = chat turns run against the Qwen realtime speech-to-speech
	// brain, nil = local LLM+TTS pipeline. A config PUT applies to the NEXT
	// session (see qwen.go).
	qwenCfg *qwenrt.Config
	// pipecatURL != "" selects the Pipecat brain (a bot serving Pipecat's
	// WebSocket transport); it shares the cloud-brain code path with qwen.
	pipecatURL string
	// release is called exactly once when the session is removed (channel slot
	// teardown); nil for non-channel sessions. Invoked from Manager.remove,
	// whose map-delete-under-lock guarantees a single call.
	release   func()
	greetOnce sync.Once // on engine Ready or audio-only peer connection

	// turnMode is this session's resolved turn-taking mode, frozen at create:
	// "local" (default) or "server_vad"/"smart_turn" (cloud VAD, qwen mode
	// only — see cloudvad.go). A config PUT applies to the NEXT session.
	turnMode string
	turnLive TurnModeConfig

	onClose func()
}

// TurnModeConfig is the live turn-taking selection the console edits (config
// group "turn"), read fresh at each session start. Zero values = keep the
// startup flag defaults.
type TurnModeConfig struct {
	Mode           string  // "local" / "server_vad" / "smart_turn"
	GraceMS        int     // local: override --turn-grace-ms when > 0
	MinInterruptMS int     // local: override --turn-min-interrupt-ms when != 0
	VadThreshold   float64 // server_vad tuning (0 = server default)
	VadSilenceMS   int     // server_vad tail silence (0 = server default)
}

// ErrNoFreeWorker is returned when every avatar worker is already serving a
// session. The signaling layer maps it to 503 so visitors see "busy, retry"
// instead of a generic failure.
var ErrNoFreeWorker = errors.New("all avatar workers busy")

// Worker is one avatar-engine endpoint in the dispatch pool. Each engine
// serves a single session at a time, so cored assigns at most one live
// session per worker and picks a free one at session create.
type Worker struct {
	Addr   string
	Detail string // Health detail captured at startup (engine type banner)
	// Engine is the id parsed out of Detail ("musetalk"/"flashhead"/...).
	// Dispatch filters on it so a channel bound to one engine never lands on
	// another. Empty = unrecognized banner; such a worker only serves
	// unbound channels.
	Engine string
	Client *engineclient.Client
	busy   string // session id currently holding this worker ("" = free)
	// draining: the pool reconciler found this worker unhealthy while it was
	// serving a session. It keeps that session to the end but takes no new
	// ones, and is reaped on release. See pool.go.
	draining bool
}

func NewWorker(addr, detail string, cli *engineclient.Client) *Worker {
	return &Worker{Addr: addr, Detail: detail, Engine: EngineFromDetail(detail), Client: cli}
}

// EngineFromDetail maps a worker's Health banner to an engine id. The banners
// come from the workers themselves ("musetalk 1.5 avatar engine", "flashhead
// avatar engine", "wav2lipLS avatar engine (face_size=384)").
func EngineFromDetail(detail string) string {
	d := strings.ToLower(detail)
	switch {
	case strings.Contains(d, "musetalk"):
		return "musetalk"
	case strings.Contains(d, "flashhead"):
		return "flashhead"
	case strings.Contains(d, "wav2lip"):
		return "wav2lipls"
	}
	return ""
}

// Manager creates and tracks sessions, dispatching each onto a free worker
// from the pool (every worker is single-session).
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	workers  []*Worker
	stun     []string
	counter  int64

	// Hot-swappable clients: admin config PUTs replace these while sessions
	// are live, so sessions must read them through LLM()/TTS() each turn.
	cliMu     sync.RWMutex
	tts       *tts.Client
	llm       core.ChatProvider
	retriever core.Retriever // nil = RAG off
	reranker  core.Reranker  // nil = vector order final (EE plugs in)
	ragOpts   RAGOptions

	// Idle-local assets, keyed by avatar id (see idle.go). An avatar with no
	// entry runs engine-driven idle instead. Mutex-guarded: the idle-bake apply
	// path writes it while sessions are being created.
	idleMu       sync.RWMutex
	idles        map[string]*AvatarIdle
	noIdleWarned map[string]bool // avatars already logged as engine-driven idle
	silencePkt   []byte
	videoCodec   string // "vp8" (default) or "h264"
	// avatarCurrent returns the live config.avatar.current (read fresh at each
	// session start; nil = "default"). avatarAssetsDir is the avatar-assets base
	// dir as the WORKER sees it, used to resolve a built-in id to a cond_image
	// path the worker can stat.
	avatarCurrent   func() string
	avatarAssetsDir string
	// avatarResolve overrides the built-in catalog resolution when set —
	// app wires a resolver that also maps trained:<jobId> likenesses to their
	// artifact portraits (a DB lookup this package must stay free of).
	avatarResolve func(id string) string
	// mouthJSON returns marshaled config.avatar.mouth ("" = none); sent to the
	// worker as a session-start SetAction so saved lip-blend defaults apply to
	// all sessions. Marshal lives in the wiring layer to keep this pkg config-free.
	mouthJSON func() string
	asr       *asrclient.Client
	turnDet   core.TurnDetector // nil = no semantic turn-taking (legacy)
	turnCfg   TurnConfig
	// turnModeSource returns the live console turn-mode selection (config
	// group "turn"); nil = always local with flag defaults. Read fresh at each
	// session start, like avatarCurrent.
	turnModeSource func() TurnModeConfig
	// instinctSource returns the live "instinct" config group; read once per
	// session at create, like turnModeSource. nil = layer disabled.
	instinctSource func() InstinctConfig
	// qwenSource resolves a brain selection into a Qwen realtime dial config
	// (nil = local LLM+TTS pipeline; see qwen.go). The argument is a frozen
	// channel snapshot's brain, or nil to read the live console selection.
	// Called once per session at create, like turnModeSource; nil func = qwen
	// credentials not provided at startup.
	qwenSource func(frozen *BrainConfig) *qwenrt.Config
	// pipecatSource resolves a brain selection into a Pipecat bot URL ("" =
	// not the pipecat brain). Same per-session resolution as qwenSource.
	pipecatSource func(frozen *BrainConfig) string
}

func NewManager(workers []*Worker, stun []string, ttsClient *tts.Client) *Manager {
	return &Manager{
		sessions: make(map[string]*Session),
		workers:  workers,
		stun:     stun,
		tts:      ttsClient,
	}
}

// acquireWorker claims a free worker for sid (nil = all busy). busy is
// authoritative on its own: it is set here before the session registers in
// m.sessions, and cleared by remove()/the create error paths — do NOT
// cross-check m.sessions, a session mid-create isn't registered yet.
// acquireWorker claims a free worker for sid. engine != "" restricts the
// choice to workers of that engine — a channel bound to one engine must never
// be served by another, because each engine drives its own material and the
// visitor would see a different person.
func (m *Manager) acquireWorker(sid, engine string) *Worker {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		// Skip draining workers: they are on their way out of the pool and
		// must not pick up new sessions.
		if w.busy != "" || w.draining {
			continue
		}
		if engine != "" && w.Engine != engine {
			continue
		}
		w.busy = sid
		return w
	}
	return nil
}

// hasEngine reports whether the pool contains any worker of an engine, busy or
// not. Used to tell "all busy, retry" apart from "this channel's engine is not
// deployed at all" — very different problems for the operator.
func (m *Manager) hasEngine(engine string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		if w.Engine == engine {
			return true
		}
	}
	return false
}

func (m *Manager) releaseWorker(sid string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		if w.busy == sid {
			w.busy = ""
		}
	}
	// A worker that went unhealthy mid-session leaves the pool now that its
	// session is over.
	m.reapDrainedLocked()
}

// PlayAction queues the named one-shot clip on this session's video track: it
// plays at the next idle tick and the track returns to the idle loop after.
// Actions layer on the same baked-frame domain as the idle loop, so they are
// only meaningful while idle — a running speech turn keeps priority and
// preempts the clip. A session whose avatar has no idle material of its own has
// no actions either (the visitor action bar is empty for it).
func (s *Session) PlayAction(id string) error {
	if s.idleSet == nil {
		return errors.New("this avatar has no baked idle material, so it has no actions")
	}
	clip := s.idleSet.Actions[id]
	if clip == nil {
		return errors.New("unknown action " + id)
	}
	venc, _ := s.encoders()
	if venc == nil {
		return errors.New("session not ready")
	}
	return venc.PlayAction(clip)
}

// SetTurnModeSource wires the live console turn-mode selection (config group
// "turn") into session creation; read fresh per session, like SetAvatarSource.
func (m *Manager) SetTurnModeSource(fn func() TurnModeConfig) { m.turnModeSource = fn }

// InstinctConfig mirrors config.Instinct without importing the config package.
type InstinctConfig struct {
	Enabled       bool
	Provider      string
	BaseURL       string
	APIKey        string
	Model         string
	ProxyURL      string
	TimeoutMS     int
	MinIntervalMS int
	MaxPerTurn    int
	CooldownMS    int
	ClipMinP      float64
	CommitMinP    float64
	PartialMinP   float64
}

// SetInstinctSource wires the live instinct selection (config group
// "instinct") into session creation; read fresh per session.
func (m *Manager) SetInstinctSource(fn func() InstinctConfig) { m.instinctSource = fn }

// clipDescriptions are the one-line meanings handed to the decision model as
// the criteria of each available clip. Keyed by the clip id convention used by
// the bake pipeline; unknown ids fall back to the id itself.
var clipDescriptions = map[string]string{
	"wave":      "挥手：打招呼、告别、被叫到名字时",
	"nod":       "点头：认同、确认、表示在认真听",
	"shake":     "摇头：否定、拒绝、无奈",
	"think":     "思考：歪头、停顿，表示在想",
	"listen":    "倾听：微微前倾，专注听对方说",
	"celebrate": "庆祝：开心、恭喜、好消息",
	"comfort":   "安抚：对方难过或疲惫时的温和回应",
	"bow":       "鞠躬：道谢、道歉、郑重欢迎",
	"laugh":     "大笑：对方说了好笑的话、气氛轻松",
	"shy":       "害羞：被夸、被撩、不好意思",
	"wink":      "眨眼：俏皮、调皮、小得意",
	"smile":     "微笑：友好回应、轻度认同",
}

// startInstinct builds this session's instinct engine from the live config and
// the avatar's installed clips. No clips -> no engine (nothing to act with).
func (s *Session) startInstinct(cfg InstinctConfig) {
	if !cfg.Enabled || s.idleSet == nil || len(s.idleSet.ActionIDs) == 0 {
		return
	}
	clips := map[string]string{}
	for _, id := range s.idleSet.ActionIDs {
		d := clipDescriptions[id]
		if d == "" {
			d = id
		}
		clips[id] = d
	}
	var primary instinct.Provider = instinct.Rules{}
	var fallback instinct.Provider
	if cfg.Provider == "jev" {
		j, err := instinct.NewJev(instinct.JevConfig{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Model: cfg.Model,
			ProxyURL: cfg.ProxyURL, Timeout: time.Duration(cfg.TimeoutMS) * time.Millisecond, RPM: 1000})
		if err != nil {
			log.Printf("[instinct %s] jev unavailable (%v); using rules", s.ID, err)
		} else {
			primary, fallback = j, instinct.Rules{}
			go j.Warm(context.Background())
		}
	}
	s.inst = instinct.New(instinct.Options{
		Provider: primary, Fallback: fallback,
		Timeout:     time.Duration(cfg.TimeoutMS) * time.Millisecond,
		MinInterval: time.Duration(cfg.MinIntervalMS) * time.Millisecond,
		MaxPerTurn:  cfg.MaxPerTurn,
		Cooldown:    time.Duration(cfg.CooldownMS) * time.Millisecond,
		Thresholds:  instinct.Thresholds{ClipMinP: cfg.ClipMinP, CommitMinP: cfg.CommitMinP, PartialMinP: cfg.PartialMinP},
		Clips:       clips,
		LogTag:      s.ID,
		// Clips live in the baked-frame domain and only play while idle; a
		// reply in progress keeps the picture, so report "not playable" and
		// let the pacer try again on the next ask.
		Act: func(id string) bool {
			if s.speaking.Load() {
				return false
			}
			return s.PlayAction(id) == nil
		},
		Observe: func(d instinct.Decision) {
			s.dcSendJSON(map[string]any{"type": "instinct", "phase": d.Phase, "provider": d.Provider,
				"clip": d.Clip, "reason": d.Reason, "latency_ms": d.Latency.Milliseconds(),
				"answers": d.Answers})
		},
	})
	log.Printf("[instinct %s] on: provider=%s clips=%v", s.ID, primary.Name(), s.idleSet.ActionIDs)
}

// instinctEvent feeds FSM events into the instinct engine (see startInstinct).
func (s *Session) instinctEvent(ev Event) {
	e := s.inst
	if e == nil {
		return
	}
	switch ev.Type {
	case EvUserSpeechStart:
		e.UserSpeechStart()
	case EvTranscript:
		e.UserText(ev.Text, true)
	case EvAgentSpeechStart:
		e.AgentSpeechStart()
	case EvAgentSpeechEnd, EvInterrupted:
		e.Idle()
	}
}

// instinctUserText / instinctAgentText are the text feeds that are not FSM
// events: the cloud transcript and the streaming reply text (both brains).
func (s *Session) instinctUserText(text string) {
	if s.inst != nil {
		s.inst.UserText(text, true)
	}
}

func (s *Session) instinctAgentText(delta string) {
	if s.inst != nil {
		s.inst.AgentText(delta, false)
	}
}

// dcSendJSON ships an arbitrary JSON object over the DataChannel (additive to the
// {"status":...} and {"type":"event",...} shapes; unknown shapes are ignored by
// older pages).
func (s *Session) dcSendJSON(obj map[string]any) {
	s.dcMu.Lock()
	dc := s.dc
	s.dcMu.Unlock()
	if dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return
	}
	b, _ := json.Marshal(obj)
	_ = dc.SendText(string(b))
}

// SetVideoCodec selects the session video codec ("vp8" or "h264"); it must
// match the idle assets when idle-local mode is on.
func (m *Manager) SetVideoCodec(c string) { m.videoCodec = c }

// SetAvatarSource wires the live avatar selection into the engine: current()
// returns config.avatar.current (read at each session start, so a non-hot
// avatar PUT applies to the NEXT session), and assetsDir is the avatar-assets
// base dir as the avatar worker sees it. Built-in ids resolve to a cond_image
// portrait path. An explicit selection must resolve before worker dispatch.
func (m *Manager) SetAvatarSource(current func() string, assetsDir string) {
	m.avatarCurrent = current
	m.avatarAssetsDir = assetsDir
}

// SetAvatarResolver overrides the id→portrait resolution used at session
// start (and shared with the idle-bake admin extension). Set by app to add
// trained:<jobId> lookups on top of the built-in catalog.
func (m *Manager) SetAvatarResolver(fn func(id string) string) { m.avatarResolve = fn }

// ResolveAvatar maps an avatar id to a worker-readable portrait path using
// the active resolver ("" = no override / unknown).
func (m *Manager) ResolveAvatar(id string) string {
	if m.avatarResolve != nil {
		return m.avatarResolve(id)
	}
	// ResolveAny also handles "bake:*" ids (baked avatar DIRECTORIES, which
	// MuseTalk/wav2lipLS consume) on top of the built-in portrait files.
	return avatarcatalog.ResolveAny(id, m.avatarAssetsDir)
}

// SetMouthParams wires live config.avatar.mouth (JSON) into the session-start
// SetAction so saved wav2lipLS lip-blend defaults apply to every session.
func (m *Manager) SetMouthParams(fn func() string) { m.mouthJSON = fn }

// SetLLM enables chat-mode turns (/human type=chat). Safe to call while
// sessions are live (hot config apply); pass nil to disable chat.
func (m *Manager) SetLLM(c core.ChatProvider) {
	m.cliMu.Lock()
	m.llm = c
	m.cliMu.Unlock()
}

// SetTTS swaps the TTS client (hot config apply).
func (m *Manager) SetTTS(c *tts.Client) {
	m.cliMu.Lock()
	m.tts = c
	m.cliMu.Unlock()
}

// LLM returns the current chat provider (nil = chat unavailable).
func (m *Manager) LLM() core.ChatProvider {
	m.cliMu.RLock()
	defer m.cliMu.RUnlock()
	return m.llm
}

// TTS returns the current TTS client.
func (m *Manager) TTS() *tts.Client {
	m.cliMu.RLock()
	defer m.cliMu.RUnlock()
	return m.tts
}

// SetASR enables voice input: browser-mic audio is segmented + transcribed by
// the ASR worker and each utterance runs a chat turn.
func (m *Manager) SetASR(c *asrclient.Client) { m.asr = c }

// SetTurnDetector enables semantic turn-taking: instead of answering every
// ASR utterance immediately, sessions consult td to decide whether the user
// has finished, coalescing mid-thought pauses and filtering backchannels. cfg
// carries the timing knobs. nil td = legacy immediate behavior.
func (m *Manager) SetTurnDetector(td core.TurnDetector, cfg TurnConfig) {
	m.turnDet = td
	m.turnCfg = cfg
}

func (m *Manager) codec() string {
	if m.videoCodec != "" {
		return m.videoCodec
	}
	return "vp8"
}

func (m *Manager) Get(id string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// GetWithToken authorizes only a live visitor session. Session lookup and
// verification share the lock with removal, so there is no separate token
// registry to expire or keep in sync.
func (m *Manager) GetWithToken(id, token string) *Session {
	digest := sha256.Sum256([]byte(token))
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.sessions[id]
	if s == nil || s.tokenDigest == nil || subtle.ConstantTimeCompare(digest[:], s.tokenDigest[:]) != 1 {
		return nil
	}
	return s
}

func (m *Manager) remove(id string) {
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	if s != nil {
		s.tokenDigest = nil
	}
	m.mu.Unlock()
	// Only the first remover owns teardown. Keep the worker busy until
	// the stream and peer have been closed, even if another remover races us.
	if s == nil {
		return
	}
	s.close()
	if s.release != nil {
		s.release()
	}
}

func (m *Manager) nextID() string {
	n := atomic.AddInt64(&m.counter, 1)
	return fmt.Sprintf("%06d", 100000+n)
}

// CreateFromOffer uses the manager's live clients without issuing a visitor
// token (e.g. the admin playground).
func (m *Manager) CreateFromOffer(offerSDP string) (answerSDP, sessionID string, err error) {
	return m.create(offerSDP, "", nil, nil, nil)
}

// NextSessionID mints a session id up front, so a channel offer can reserve its
// concurrency slot under the very id the session will be created with.
func (m *Manager) NextSessionID() string { return m.nextID() }

// CreateFromOfferChannel builds a session bound to a published channel's frozen
// client bundle, under a caller-provided session id (wantID, from
// NextSessionID). On success, onRelease frees the channel's slot exactly once
// when the session ends. On error the caller still owns the reservation.
func (m *Manager) CreateFromOfferChannel(offerSDP, wantID string, bundle *ClientBundle, onRelease func()) (answerSDP, sessionID string, err error) {
	return m.create(offerSDP, wantID, bundle, onRelease, nil)
}

// CreateVisitor handles raw offers (empty wantID and nil bundle) and channel
// offers (same reservation contract as CreateFromOfferChannel). Only the
// caller receives the token, and only after successful negotiation.
func (m *Manager) CreateVisitor(offerSDP, wantID string, bundle *ClientBundle, onRelease func(), requireToken bool) (answerSDP, sessionID, token string, err error) {
	var tokenOut *string
	if requireToken {
		tokenOut = &token
	}
	answerSDP, sessionID, err = m.create(offerSDP, wantID, bundle, onRelease, tokenOut)
	return answerSDP, sessionID, token, err
}

func (m *Manager) create(offerSDP, wantID string, bundle *ClientBundle, onRelease func(), tokenOut *string) (answerSDP, sessionID string, err error) {
	sessionID = wantID
	if sessionID == "" {
		sessionID = m.nextID()
	}
	ctx, cancel := context.WithCancel(context.Background())

	s := &Session{
		ID: sessionID, mgr: m, asr: m.asr,
		ctx: ctx, cancel: cancel, createdAt: time.Now(),
		bundle: bundle, release: onRelease, tools: newToolRegistry(),
	}
	if bundle != nil && bundle.AudioOnly {
		peer, err := rtc.NewAudio(m.stun)
		if err != nil {
			cancel()
			return "", "", fmt.Errorf("new audio peer: %w", err)
		}
		s.peer = peer
		s.replies = mediaenc.NewReplyPacer(peer.Audio)
		return s.negotiate(offerSDP, nil, tokenOut)
	}

	// Resolve the effective avatar FIRST: it decides which engine can serve this
	// session. Only check for a miss after the trained-avatar resolver has
	// had a chance to supply a path.
	avatarID := m.currentAvatarID()
	// A channel's frozen avatar WINS over the live global selection — that is
	// the whole point of binding: switching the console's global avatar must
	// not change the face of an already-published channel.
	if bundle != nil {
		avatarID = m.EffectiveAvatarID(bundle.Avatar)
	}
	condImage := m.ResolveAvatar(avatarID)
	if err := avatarcatalog.ValidateResolution(avatarID, condImage); err != nil {
		cancel()
		return "", "", err
	}

	// Engine binding: a channel bound to one engine must not be served by
	// another, since each engine drives its own material.
	//
	// The bundle's engine is the channel's frozen intent. Fall back to the
	// avatar's own engine so the unbundled paths are covered too — the visitor
	// default and the admin playground both come through here with bundle == nil
	// and inherit the live global avatar.
	wantEngine := ""
	if bundle != nil {
		wantEngine = bundle.Engine
	}
	if wantEngine == "" {
		wantEngine = avatarcatalog.EngineFor(avatarID)
	}
	worker := m.acquireWorker(sessionID, wantEngine)
	if worker == nil {
		cancel()
		if wantEngine != "" && !m.hasEngine(wantEngine) {
			// Not "busy" but "not deployed" — very different for the operator.
			return "", "", fmt.Errorf("%w: no worker running engine %q",
				ErrNoFreeWorker, wantEngine)
		}
		return "", "", ErrNoFreeWorker
	}
	// The bundled default portrait switches FlashHead back after a preset.
	// Other engines have their own default and cannot load that JPEG.
	if avatarID == "default" && worker.Engine != "flashhead" {
		condImage = ""
	}
	stream, err := worker.Client.AE.Session(ctx)
	if err != nil {
		cancel()
		m.releaseWorker(sessionID)
		return "", "", fmt.Errorf("open engine session: %w", err)
	}
	peer, err := rtc.New(m.stun, m.codec())
	if err != nil {
		cancel()
		m.releaseWorker(sessionID)
		return "", "", fmt.Errorf("new peer: %w", err)
	}

	// This avatar's own idle material. Nil = it has none, so the session runs
	// with idle-local OFF and the worker drives the engine with silence: costs
	// GPU, but shows the right person. Baking this avatar an idle puts it back
	// on the zero-cost replay path.
	idleSet := m.idleFor(avatarID)
	if idleSet == nil {
		m.warnNoIdleOnce(avatarID)
	}

	s.stream, s.peer = stream, peer
	s.idleSet, s.silencePkt, s.videoCodec = idleSet, m.silence(), m.codec()
	// Viewer PLI/FIR -> keyframe: speech frames are re-keyed by the worker,
	// the idle replay re-enters its loop at a keyframe.
	peer.SetKeyframeHandler(s.onKeyframeRequest)
	if idleSet != nil {
		s.idle = idleSet.Idle
	}
	return s.negotiate(offerSDP, &pb.SessionSpec{SessionId: sessionID, AvChunks: true,
		AvatarId: avatarID, CondImage: condImage,
		IdleLocal: s.idle != nil, VideoCodec: s.videoCodec}, tokenOut)
}

// Both media paths share the same conversation and peer lifecycle. Only a
// worker-backed session has a SessionSpec and waits for engine readiness.
func (s *Session) negotiate(offerSDP string, spec *pb.SessionSpec, tokenOut *string) (string, string, error) {
	m, sessionID, peer, bundle := s.mgr, s.ID, s.peer, s.bundle
	s.fsm = newConvFSM(func(ev Event) {
		s.emitEvent(ev)
		s.instinctEvent(ev)
	})
	if s.replies == nil && m.instinctSource != nil {
		s.startInstinct(m.instinctSource())
	}

	// Resolve this session's brain (config group "brain", frozen for the
	// session's lifetime): non-nil = Qwen realtime speech-to-speech, nil =
	// local LLM+TTS. A channel bundle's published snapshot wins over the live
	// console selection. Resolved before turn mode — cloud turn modes need it.
	if m.qwenSource != nil {
		var frozen *BrainConfig
		if bundle != nil {
			frozen = bundle.Brain
		}
		s.qwenCfg = m.qwenSource(frozen)
	}
	if m.pipecatSource != nil {
		var frozen *BrainConfig
		if bundle != nil {
			frozen = bundle.Brain
		}
		s.pipecatURL = m.pipecatSource(frozen)
	}

	// Resolve this session's turn-taking mode from the live console selection
	// (frozen for the session's lifetime; cloud modes need the qwen brain).
	tm := TurnModeConfig{}
	if m.turnModeSource != nil {
		tm = m.turnModeSource()
	}
	mode := tm.Mode
	if mode != "server_vad" && mode != "smart_turn" {
		mode = "local"
	}
	if mode != "local" && !s.qwenMode() {
		log.Printf("[session %s] turn mode %q needs the qwen realtime brain; falling back to local", sessionID, mode)
		mode = "local"
	}
	s.turnMode, s.turnLive = mode, tm

	if m.turnDet != nil && mode == "local" {
		// Console-tuned knobs override the startup flags for this session.
		cfg := m.turnCfg
		if tm.GraceMS > 0 {
			cfg.GraceMS = tm.GraceMS
		}
		if tm.MinInterruptMS != 0 {
			cfg.MinInterruptMS = tm.MinInterruptMS
		}
		s.turn = newTurnOrchestrator(s, m.turnDet, cfg)
	}
	// The engine can reach EOF and the peer can fail while Answer is still
	// gathering candidates. Wait for registration to transfer ownership of
	// the quota, or cancellation if negotiation rolls back.
	registered := make(chan struct{})
	s.onClose = func() {
		select {
		case <-registered:
			m.remove(sessionID)
		case <-s.ctx.Done():
		}
	}

	if s.qwenMode() && s.replies == nil {
		// Pre-warm the realtime WebSocket so the first turn doesn't pay the
		// ~1s dial+handshake (qwenConn redials lazily if this races/fails).
		go func() { _, _ = s.qwenConn() }()
	}

	if s.qwenRAGUnavailable() {
		// Fail loudly rather than answering ungrounded: the console shows a
		// knowledge base attached, but this session cannot consult it.
		log.Printf("[session %s] ⚠ 知识库已配置但本会话用不上："+
			"云端大脑 + 云端轮次(%s)下服务端在收到问题的同时就开始生成，"+
			"没有插入检索结果的时机。把「对话轮次」切到本地即可恢复。", sessionID, s.turnMode)
	}

	if s.asr != nil && (s.llmClient() != nil || s.qwenMode()) {
		// Voice input: the browser may send a mic audio track (sendrecv offer).
		peer.PC.OnTrack(func(track *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
			if track.Kind() != webrtc.RTPCodecTypeAudio {
				return
			}
			log.Printf("[session %s] mic track up: %s", sessionID, track.Codec().MimeType)
			if s.cloudVADMode() {
				// Turn-taking delegated to the qwen server (see cloudvad.go):
				// the local VAD/ASR/turn stack is bypassed for this session.
				go s.listenMicCloud(track)
			} else {
				go s.listenMic(track)
			}
		})
	}

	var mediaOnce sync.Once
	peer.PC.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		log.Printf("[session %s] conn state: %s", sessionID, state)
		switch state {
		case webrtc.PeerConnectionStateConnected:
			if s.replies != nil {
				mediaOnce.Do(func() {
					go s.replies.Run(s.ctx)
					if s.qwenMode() {
						go func() { _, _ = s.qwenConn() }()
					}
					// If the offer includes chat, wait for it to open so the
					// greeting's start and subtitle reach the browser too.
					if !peer.ExpectsData {
						s.greet()
					}
				})
			}
		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			s.onClose()
		case webrtc.PeerConnectionStateDisconnected:
			// A page refresh usually skips the clean close, and ICE takes ~30s
			// to reach failed — meanwhile this session holds the single engine
			// slot and every reconnect bounces off "engine busy". Give the ICE
			// a short grace to recover, then free the slot.
			go func() {
				timer := time.NewTimer(4 * time.Second)
				defer timer.Stop()
				select {
				case <-s.ctx.Done():
				case <-timer.C:
					if peer.PC.ConnectionState() == webrtc.PeerConnectionStateDisconnected {
						log.Printf("[session %s] disconnected >4s, releasing", sessionID)
						s.onClose()
					}
				}
			}()
		}
	})

	// Subtitle/typing feed: if the browser opens a DataChannel, reply text
	// streams over it alongside the media (no extra transport or auth).
	peer.PC.OnDataChannel(func(dc *webrtc.DataChannel) {
		log.Printf("[session %s] datachannel up: %s", sessionID, dc.Label())
		s.dcMu.Lock()
		s.dc = dc
		s.dcMu.Unlock()
		if s.replies != nil {
			dc.OnOpen(s.greet)
		}
		dc.OnMessage(func(msg webrtc.DataChannelMessage) {
			// application-level ping/pong keepalive
			if string(msg.Data) == "ping" {
				_ = dc.SendText("pong")
				return
			}
			// Live debug control: {"type":"mouth", ...knobs} -> forward knobs to
			// the worker as a SetAction (wav2lipLS applies live; others ignore).
			var raw map[string]json.RawMessage
			if json.Unmarshal(msg.Data, &raw) != nil {
				return
			}
			var typ string
			if tv, ok := raw["type"]; ok {
				_ = json.Unmarshal(tv, &typ)
			}
			if typ == "mouth" && s.stream != nil {
				delete(raw, "type")
				if b, err := json.Marshal(raw); err == nil {
					_ = s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_SetAction{
						SetAction: &pb.SetAction{Action: "mouth:" + string(b)}}})
				}
				return
			}
			// Host-page ability registration and blocking-call results.
			s.handleAbilities(typ, msg.Data)
		})
	})

	if spec != nil {
		go s.recvLoop()
		if err := s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_Start{Start: spec}}); err != nil {
			s.close()
			return "", "", fmt.Errorf("send sessionspec: %w", err)
		}

		// Apply saved mouth-blend defaults right after SessionSpec on the ordered
		// stream (worker has created the session before it applies). wav2lipLS
		// consumes "mouth:{json}"; other engines ignore it.
		if m.mouthJSON != nil {
			if mj := m.mouthJSON(); mj != "" {
				_ = s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_SetAction{
					SetAction: &pb.SetAction{Action: "mouth:" + mj}}})
			}
		}
	}
	answerSDP, err := peer.Answer(offerSDP)
	if err != nil {
		s.close()
		return "", "", fmt.Errorf("answer: %w", err)
	}

	// Both media paths reach this point only after Answer succeeds. Publish
	// the digest with the session, keeping the bearer token off Session.
	if tokenOut != nil {
		*tokenOut = rand.Text()
		digest := sha256.Sum256([]byte(*tokenOut))
		s.tokenDigest = &digest
	}
	m.mu.Lock()
	m.sessions[sessionID] = s
	m.mu.Unlock()
	close(registered)
	log.Printf("[session %s] created", sessionID)
	return answerSDP, sessionID, nil
}

// llmClient/ttsClient/retrieverConf return this session's clients: the frozen
// channel bundle if present, else the manager's live globals. Reads are
// lock-free for channel sessions (bundle is immutable after construction) and
// fall through to the manager's RLock-guarded accessors otherwise — so the
// global hot path is unchanged.
func (s *Session) llmClient() core.ChatProvider {
	if s.bundle != nil {
		return s.bundle.LLM
	}
	return s.mgr.LLM()
}

func (s *Session) ttsClient() *tts.Client {
	if s.bundle != nil {
		return s.bundle.TTS
	}
	return s.mgr.TTS()
}

func (s *Session) retrieverConf() (core.Retriever, core.Reranker, RAGOptions) {
	if s.bundle != nil {
		return s.bundle.Retriever, s.bundle.Reranker, s.bundle.RAGOpts
	}
	return s.mgr.retrieverConf()
}

// sinceTurnMs returns ms elapsed since the current turn began.
func (s *Session) sinceTurnMs() int64 {
	return (time.Now().UnixNano() - s.turnStart.Load()) / 1e6
}

// listenMic forwards the browser's mic Opus packets to the ASR worker and
// reacts to its events: speech onset barges in over a talking avatar, and
// each final transcript runs a chat turn (same path as typed /human chat).
func (s *Session) listenMic(track *webrtc.TrackRemote) {
	stream, err := s.asr.ASR.Session(s.ctx)
	if err != nil {
		log.Printf("[session %s] asr session: %v", s.ID, err)
		return
	}
	if err := stream.Send(&pbasr.ClientFrame{Msg: &pbasr.ClientFrame_Start{
		Start: &pbasr.SessionSpec{SessionId: s.ID, Codec: "opus", Language: "zh",
			WantUtteranceAudio: s.turn != nil},
	}}); err != nil {
		log.Printf("[session %s] asr start: %v", s.ID, err)
		return
	}

	// worker -> cored: VAD edges + transcripts
	go func() {
		for {
			sf, err := stream.Recv()
			if err != nil {
				if s.ctx.Err() == nil {
					log.Printf("[session %s] asr recv ended: %v", s.ID, err)
				}
				return
			}
			switch x := sf.Msg.(type) {
			case *pbasr.ServerFrame_Vad:
				if x.Vad.Speech {
					s.fsm.emit(EvUserSpeechStart, "")
				} else {
					s.fsm.emit(EvUserSpeechEnd, "")
				}
				if s.turn != nil {
					// Semantic turn-taking owns barge-in (min-duration filter).
					s.turn.onVad(x.Vad.Speech, x.Vad.Utterance)
				} else if x.Vad.Speech && s.speaking.Load() {
					// Legacy: any speech onset while speaking barges in.
					log.Printf("[session %s] mic barge-in (utt=%d)", s.ID, x.Vad.Utterance)
					s.Interrupt()
				}
			case *pbasr.ServerFrame_UtteranceAudio:
				// The utterance's audio, just ahead of its transcript — stash it
				// for the audio turn detector (only sent when s.turn != nil).
				if s.turn != nil {
					s.turn.onUtteranceAudio(x.UtteranceAudio.Utterance, x.UtteranceAudio.Pcm)
				}
			case *pbasr.ServerFrame_Transcript:
				t := x.Transcript
				log.Printf("[session %s] mic utt=%d: %q", s.ID, t.Utterance, t.Text)
				if strings.TrimSpace(t.Text) != "" {
					s.dcEmit("user", t.Text) // mirror the recognized question to the page
					s.fsm.emit(EvTranscript, t.Text)
					if s.turn != nil {
						// Hold/coalesce/commit per the turn detector.
						s.turn.onTranscript(t.Text, t.Utterance)
					} else {
						s.Chat(t.Text)
					}
				}
			case *pbasr.ServerFrame_Error:
				log.Printf("[session %s] asr error: %s", s.ID, x.Error.Message)
			}
		}
	}()

	// browser -> worker: RTP Opus payloads verbatim
	seq := uint64(0)
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			if s.ctx.Err() == nil {
				log.Printf("[session %s] mic track ended: %v", s.ID, err)
			}
			_ = stream.Send(&pbasr.ClientFrame{Msg: &pbasr.ClientFrame_Close{Close: &pbasr.Close{}}})
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		if err := stream.Send(&pbasr.ClientFrame{Msg: &pbasr.ClientFrame_Audio{
			Audio: &pbasr.AudioPacket{Data: pkt.Payload, Seq: seq},
		}}); err != nil {
			log.Printf("[session %s] asr send: %v", s.ID, err)
			return
		}
		seq++
	}
}

func (s *Session) greet() {
	if s.bundle != nil && s.bundle.Greeting != "" {
		s.greetOnce.Do(func() { go s.Speak(s.bundle.Greeting) })
	}
}

// Take a snapshot before touching either encoder. Enqueueing media can
// block until Close signals the pacer to stop.
func (s *Session) encoders() (*mediaenc.VideoEncoder, *mediaenc.AudioEncoder) {
	s.encMu.Lock()
	defer s.encMu.Unlock()
	return s.venc, s.aenc
}

func (s *Session) publishEncoders(v *mediaenc.VideoEncoder, a *mediaenc.AudioEncoder) bool {
	s.encMu.Lock()
	if s.encClosed {
		s.encMu.Unlock()
		v.Close()
		a.Close()
		return false
	}
	oldV, oldA := s.venc, s.aenc
	s.venc, s.aenc = v, a
	s.encMu.Unlock()
	if oldV != nil { // repeated Ready
		oldV.Close()
		oldA.Close()
	}
	return true
}

func (s *Session) closeEncoders() {
	s.encMu.Lock()
	s.encClosed = true
	v, a := s.venc, s.aenc
	s.venc, s.aenc = nil, nil
	s.encMu.Unlock()
	if v != nil {
		v.Close()
		a.Close()
	}
}

func (s *Session) recvLoop() {
	defer s.onClose()
	for {
		sf, err := s.stream.Recv()
		if err != nil {
			log.Printf("[session %s] recv ended: %v", s.ID, err)
			return
		}
		switch x := sf.Msg.(type) {
		case *pb.ServerFrame_Ready:
			r := x.Ready
			log.Printf("[session %s] engine ready %dx%d@%dfps sr=%d idle_local=%v codec=%s",
				s.ID, r.GetWidth(), r.GetHeight(), r.GetFps(), r.GetSampleRate(), s.idle != nil, s.videoCodec)
			// Shared start barrier so video-frame-0 and audio-packet-0 are lip-synced.
			gate := mediaenc.NewGate(2)
			venc, err := mediaenc.NewVideoEncoder(s.peer.Video, int(r.GetFps()), s.ID, gate, s.idle, s.videoCodec)
			if err != nil {
				log.Printf("[session %s] video encoder: %v", s.ID, err)
				return
			}
			aenc, err := mediaenc.NewAudioEncoder(s.peer.Audio, s.ID, gate, s.silencePkt)
			if err != nil {
				venc.Close()
				log.Printf("[session %s] audio encoder: %v", s.ID, err)
				return
			}
			if !s.publishEncoders(venc, aenc) {
				return
			}
			// Channel greeting: speak the opening line once, now that the
			// encoders exist (audio chunks would be dropped before Ready).
			s.greet()
		case *pb.ServerFrame_Video:
			// x.Video.Data is a complete VP8 frame (worker-side libvpx).
			if venc, _ := s.encoders(); venc != nil {
				_ = venc.WriteFrame(x.Video.Data)
			}
		case *pb.ServerFrame_Audio:
			// x.Audio.PcmF32Le_16K now carries a worker-encoded Opus packet.
			pkt := x.Audio.PcmF32Le_16K
			// Latency probe: a non-tiny Opus packet = real speech (silence ≈3B).
			if s.turnStart.Load() != 0 && !s.turnSpkSeen.Load() && len(pkt) > 20 {
				if s.turnSpkSeen.CompareAndSwap(false, true) {
					log.Printf("[turn %s] first speech audio from engine +%dms",
						s.ID, s.sinceTurnMs())
				}
			}
			if _, aenc := s.encoders(); aenc != nil {
				_ = aenc.WriteOpus(pkt)
			}
		case *pb.ServerFrame_SpeechEnd:
			log.Printf("[session %s] speech end (gen=%d)", s.ID, x.SpeechEnd.Gen)
			s.speaking.Store(false)
			s.fsm.to(StateIdle, EvAgentSpeechEnd, "")
			if venc, _ := s.encoders(); venc != nil {
				venc.SpeechEnd()
			}
		case *pb.ServerFrame_Stats:
			log.Printf("[session %s] stats: rtf=%.2f frames=%d",
				s.ID, x.Stats.Rtf, x.Stats.Frames)
		case *pb.ServerFrame_Error:
			log.Printf("[session %s] engine error: %s", s.ID, x.Error.GetMessage())
			return // Run onClose immediately, even if the worker never sends EOF.
		}
	}
}

// onKeyframeRequest runs on the viewer's RTCP PLI / FIR. Rate-limited: a
// burst of PLIs after one loss should cost one IDR, not one per packet.
func (s *Session) onKeyframeRequest() {
	now := time.Now().UnixNano()
	if now-s.lastKF.Load() < int64(300*time.Millisecond) {
		return
	}
	s.lastKF.Store(now)
	if venc, _ := s.encoders(); venc != nil {
		venc.RequestKeyframe()
	}
	if s.speaking.Load() {
		_ = s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_SetAction{
			SetAction: &pb.SetAction{Action: "keyframe"}}})
	}
	log.Printf("[session %s] viewer requested keyframe (PLI), speaking=%v", s.ID, s.speaking.Load())
}

func (s *Session) send(cf *pb.ClientFrame) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if err := s.ctx.Err(); err != nil {
		return err
	}
	return s.stream.Send(cf)
}

// dcEmit pushes one subtitle/state event to the browser's DataChannel (no-op
// when the browser didn't open one). Protocol matches LiveTalking:
// {"status":"start"|"ing"|"end","text":...}, plus "user" for mic transcripts.
func (s *Session) dcEmit(status, text string) {
	s.dcMu.Lock()
	dc := s.dc
	s.dcMu.Unlock()
	if dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return
	}
	b, _ := json.Marshal(map[string]string{"status": status, "text": text})
	_ = dc.SendText(string(b))
}

// emitEvent is the convFSM sink: it ships one structured event over the same
// DataChannel as a {"type":"event",...} message — additive to the {"status":...}
// subtitle protocol above (old clients ignore the unknown shape) — and logs it.
func (s *Session) emitEvent(ev Event) {
	log.Printf("[session %s] event=%s state=%s%s", s.ID, ev.Type, ev.State,
		func() string {
			if ev.Text != "" {
				return " text=" + ev.Text
			}
			return ""
		}())
	s.dcMu.Lock()
	dc := s.dc
	s.dcMu.Unlock()
	if dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
		return
	}
	b, _ := json.Marshal(map[string]any{
		"type": "event", "event": ev.Type, "state": ev.State, "text": ev.Text,
	})
	_ = dc.SendText(string(b))
}

// State returns the current FSM state string (for admin observation).
func (s *Session) State() string { return s.fsm.get().String() }

// subtitleLag approximates the fixed delay between feeding TTS pcm into the
// engine and the browser actually playing it (0.96s chunk pairing + pacing +
// jitter buffer). Subtitles are scheduled on the audio timeline plus this lag.
func (s *Session) subtitleLag() time.Duration {
	if s.replies != nil {
		return 0
	}
	return 800 * time.Millisecond
}

// pcmDur converts a 16k f32 sample count into play duration.
func pcmDur(samples int) time.Duration {
	return time.Duration(samples) * time.Second / 16000
}

// scheduleDC emits a DataChannel event at a wall-clock instant — unless the
// turn was canceled first (the interrupt path emits its own "end").
func (s *Session) scheduleDC(ctx context.Context, at time.Time, status, text string) {
	emit := func() {
		if s.replies != nil {
			s.turnMu.Lock()
			defer s.turnMu.Unlock()
		}
		if ctx.Err() == nil {
			s.dcEmit(status, text)
		}
	}
	if d := time.Until(at); d > 0 {
		time.AfterFunc(d, emit)
	} else {
		emit()
	}
}

// Speak runs an echo turn in the session's own voice. A new Speak cancels
// any in-flight turn.
//
// Qwen brain mode routes to the cloud model instead: local TTS would answer in
// a different voice than every other utterance of the session (this is what
// made the channel greeting sound like a second person).
func (s *Session) Speak(text string) {
	if s.qwenMode() && !s.pipecatMode() {
		s.qwenSpeak(text)
		return
	}
	r := s.beginReply(StateSpeaking)
	log.Printf("[turn %s] start: %q", s.ID, text)
	go func() {
		defer r.finish()
		r.synthesize(s.ttsClient(), text)
	}()
}

// Chat runs an LLM turn: stream tokens from the model, slice them into
// punctuation-bounded sentences, and speak each sentence through TTS -> engine
// as soon as it completes — first audio starts while the model is still
// generating. A new Chat/Speak (or Interrupt) cancels the in-flight turn.
func (s *Session) Chat(text string) {
	// Qwen realtime brain mode: one speech-to-speech turn replaces LLM+TTS.
	// Typed/injected text goes up as an input_text item (no utterance audio).
	if s.qwenMode() {
		s.qwenChat(text, nil)
		return
	}
	// Pin this turn's clients once: a hot config swap mid-turn shouldn't mix
	// two models inside one reply.
	llmCli, ttsCli := s.llmClient(), s.ttsClient()
	if llmCli == nil {
		log.Printf("[session %s] chat requested but no LLM configured; echoing", s.ID)
		s.Speak(text)
		return
	}
	r := s.beginReply(StateThinking)
	tctx := r.ctx
	log.Printf("[turn %s] chat start: %q", s.ID, text)

	s.histMu.Lock()
	s.history = append(s.history, llm.Message{Role: "user", Content: text})
	if len(s.history) > 20 { // keep the last 10 exchanges
		s.history = append([]llm.Message(nil), s.history[len(s.history)-20:]...)
	}
	hist := append([]llm.Message(nil), s.history...)
	s.histMu.Unlock()

	go func() {
		defer r.finish()

		// Sentence pipeline: the slicer feeds completed sentences in, the
		// speaker goroutine TTS-streams them to the engine strictly in order.
		// Subtitles ride the audio timeline: each sentence's "ing" fires when
		// its audio is estimated to start playing (playhead + fixed lag), not
		// when the LLM produced it — the model runs seconds ahead of speech.
		sentences := make(chan string, 16)
		done := make(chan struct{})
		go func() {
			defer close(done)
			llmSeen := false
			for sent := range sentences {
				if tctx.Err() != nil {
					continue // drain
				}
				if !llmSeen {
					llmSeen = true
					log.Printf("[turn %s] first sentence ready +%dms: %q",
						s.ID, s.sinceTurnMs(), sent)
				}
				r.synthesize(ttsCli, sent)
			}
		}()

		var acc strings.Builder
		flush := func(force bool) {
			t := acc.String()
			if t == "" {
				return
			}
			// hold tiny fragments ("好，") for the next boundary unless forced
			if force || len([]rune(t)) >= 6 {
				if strings.TrimSpace(t) != "" {
					select {
					case sentences <- t:
					case <-tctx.Done():
					}
				}
				acc.Reset()
			}
		}
		var tagBuf strings.Builder // partial tag spanning deltas
		think := false             // inside <think>...</think> (reasoning models)
		feedRune := func(r rune) {
			acc.WriteRune(r)
			switch r {
			case '。', '！', '？', '；', '：', '，', '.', '!', '?', ';', ',', '\n':
				flush(false)
			}
		}
		onDelta := func(delta string) {
			s.instinctAgentText(delta)
			// Strip <think>...</think> blocks (reasoning models) before the
			// sentence slicer; tags may span delta boundaries via tagBuf.
			tagBuf.WriteString(delta)
			text := tagBuf.String()
			tagBuf.Reset()
			for text != "" {
				if think {
					if i := strings.Index(text, "</think>"); i >= 0 {
						think = false
						text = text[i+len("</think>"):]
						continue
					}
					// keep a tail in case "</think>" is split across deltas
					if n := len(text); n > 8 {
						text = text[n-8:]
					}
					tagBuf.WriteString(text)
					return
				}
				if i := strings.Index(text, "<think>"); i >= 0 {
					for _, r := range text[:i] {
						feedRune(r)
					}
					think = true
					text = text[i+len("<think>"):]
					continue
				}
				// emit all but a small tail that could be a split "<think>"
				keep := 0
				if j := strings.LastIndexByte(text, '<'); j >= 0 && len(text)-j < 7 {
					keep = len(text) - j
				}
				for _, r := range text[:len(text)-keep] {
					feedRune(r)
				}
				tagBuf.WriteString(text[len(text)-keep:])
				return
			}
		}
		// flushTail ends a round: emit any held-back tail (e.g. a lone '<' that
		// wasn't a tag) and force out the last short fragment. Called once per
		// tool round, not just once per turn, so a round's speech is fully in
		// the pipeline before the next one starts.
		flushTail := func() {
			if !think {
				for _, r := range tagBuf.String() {
					feedRune(r)
				}
			}
			tagBuf.Reset()
			think = false
			flush(true)
		}

		extra := s.ragContext(tctx, text)
		var reply string
		var err error
		// Tool calling is opt-in twice over: the provider must implement the
		// optional interface (openai does, dify/coze don't) AND the host page
		// must have declared abilities. Neither = today's exact code path.
		if tp, ok := llmCli.(core.ToolChatProvider); ok && len(s.tools.specs()) > 0 {
			reply, err = s.chatTools(tctx, tp, hist, extra, onDelta, flushTail, sentences)
		} else {
			reply, err = llmCli.StreamChat(tctx, s.ID, hist, extra, onDelta)
			flushTail()
		}
		close(sentences)
		<-done
		if err != nil && tctx.Err() == nil {
			log.Printf("[session %s] llm error: %v", s.ID, err)
		}
		if reply != "" && tctx.Err() == nil {
			s.histMu.Lock()
			s.history = append(s.history, llm.Message{Role: "assistant", Content: reply})
			s.histMu.Unlock()
			log.Printf("[turn %s] llm reply (%d chars) done +%dms",
				s.ID, len([]rune(reply)), s.sinceTurnMs())
		}
	}()
}

// ChatVoice runs a chat turn for a committed VOICE turn. In qwen brain mode
// the utterance audio itself (f32le mono 16k) goes to the model when the turn
// stack captured it — tone and paralinguistics survive; otherwise identical to
// Chat(text).
func (s *Session) ChatVoice(text string, pcm []byte) {
	if s.qwenMode() {
		s.qwenChat(text, pcm)
		return
	}
	s.Chat(text)
}

// Interrupt cancels the producer and flushes the current playback queue.
func (s *Session) Interrupt() {
	s.turnMu.Lock()
	if s.turnCancel != nil {
		s.turnCancel()
		s.turnCancel = nil
	}
	if s.replies != nil {
		s.replies.Flush()
	}
	wasSpeaking := s.speaking.Swap(false)
	s.fsm.to(StateIdle, EvInterrupted, "")
	s.dcEmit("end", "")
	s.turnMu.Unlock()
	if s.qwenMode() && (wasSpeaking || s.cloudVADMode() || s.replies == nil) {
		s.qwenCancel() // abort the in-flight cloud response too
	}
	if s.replies != nil {
		return
	}
	_ = s.send(&pb.ClientFrame{Msg: &pb.ClientFrame_Interrupt{Interrupt: &pb.Interrupt{}}})
	// Drop the ~0.8s of buffered speech so the barge-in lands instantly.
	venc, aenc := s.encoders()
	if venc != nil {
		venc.Flush()
	}
	if aenc != nil {
		aenc.Flush()
	}
}

func (s *Session) IsSpeaking() bool { return s.speaking.Load() }

func (s *Session) close() {
	log.Printf("[session %s] closing", s.ID)
	s.closeEncoders()
	if s.stream != nil {
		// A stalled worker can block both an in-flight Send and the Close
		// behind it. Cancel the RPC if the graceful close cannot get through.
		timer := time.AfterFunc(time.Second, s.cancel)
		s.sendMu.Lock()
		_ = s.stream.Send(&pb.ClientFrame{Msg: &pb.ClientFrame_Close{Close: &pb.Close{}}})
		s.cancel() // no queued sender can write after Close
		s.sendMu.Unlock()
		timer.Stop()
	} else {
		s.cancel()
		s.replies.Flush()
	}
	s.qwenClose()
	if s.inst != nil {
		s.inst.Close()
	}
	s.peer.Close()
	if s.stream != nil {
		s.mgr.releaseWorker(s.ID)
	}
}
