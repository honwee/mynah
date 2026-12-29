# Changelog

## Unreleased

### VRM browser avatar prototype

- The [browser lab](docs/design/vrm-browser-avatar-prototype.md) animates Pip or a local VRM/glTF model from an audio file or microphone (#15).
- Opt-in `audio_only` channels send CPU-encoded Opus replies over WebRTC without allocating an avatar worker. Live replies still require cored, PostgreSQL and a speech provider. Channel access and concurrency limits still apply (#16).
- Refined Mandarin mouth shapes and added timing diagnostics and a reduced-resolution mode. Cloud voice activity detection now handles interruptions during audio bursts (#17).

### Security and deployment

- Git ignores local Compose environment files, including `.env.prod`, and keeps the example templates (#14).
- Operators can bind inference workers to a private or loopback IP (#25) and restrict MuseTalk bake loads, preloads and publication to a trusted directory (#27).
- The bundled visitor pages, SDK and VRM lab support optional per-session tokens for visitor controls (#26).
- Cloud builders can verify individual bootstrap downloads (#30) and defer PostgreSQL initialization so each clone generates its own password on first start (#33).
- Opt-in avatar editing lets the console and admin API change a video channel's avatar with per-engine quota checks while preserving its other published settings (#31).
- Optional admin JWT revocation invalidates the account's earlier tokens on password change. The caller must sign in again when this is enabled (#35).

### Bug fixes and setup

- The wav2lipLS worker accepts the 256 checkpoint selector (#12) and detects the model size from the weights (#24).
- Fixed stalls in document chunking and crashes on incomplete Pipecat audio frames. Nonpositive `top_k` now defaults to five in RAG and the knowledge-base search test (#13, #20).
- Failed or cancelled SDK connections release the microphone and peer connection for retries (#18). Session teardown fixes encoder races and releases workers and channel slots (#21).
- Fixed local Ollama installation in the setup wizard (#20) and FlashHead parsing of `.env` comments (#23).
- Model installers read Compose paths with `--compose`. Added `init-dev-tls.sh` for local HTTPS and updated both quickstarts (#28).
- cored discards retrieval and reranking results that arrive after the RAG deadline (#32).
- Voice cloning preserves the first nonempty clip's filename when forwarding unconverted audio (#36).
- Avatar training and motion uploads now reject duplicate `video` fields with HTTP 400 and return HTTP 413 as soon as a video exceeds 200 MiB.
- Full Compose shares training and motion uploads between cored and avatartrain at the same absolute paths. Training, motion extraction and idle baking now all honor `IDLEBAKE_PORT`.

### Tests

- Added coverage for authentication, configuration precedence, client construction, channel snapshots and session cleanup (#29).
- Added tests for streaming TTS, voice cloning, reranking and document parsing (#34).
- Added tests for the turn detection client, avatar training and motion extraction (#37).
- Added coverage for the ASR and avatar-engine gRPC clients, PostgreSQL connection failures and migration retries.
- Added `bash scripts/test-all.sh` for local Go race tests, optional PostgreSQL tests, JavaScript, shell and Python suites.
- Added static checks for both Compose manifests, including the shared upload volume. No runtime Compose smoke test was performed.

### Dependencies

- Updated CI from `actions/setup-python` v5 to v7 (#9) and added `github.com/pion/opus` v0.2.0 for audio-only replies (#16).

### Documentation

- Updated the English and Chinese visitor API, channel and browser avatar guides, including session credentials, worker capacity and audio-only integration (#38).

### Upgrade notes

#### Automatic changes

- **wav2lipLS selection (#12).** Dev Compose changed the `FACE_SIZE` fallback and derived checkpoint filename from 384 to 256. Set `FACE_SIZE=384` to keep the previous selection. The standalone worker still defaults to 384.
- **Channel config (#16).** The public channel configuration response now includes `audio_only`.
- **Channel access (#19).** Switching to public access clears the channel token. Switching back issues a new token atomically, so share the updated link. Saving again in token mode preserves a valid key.
- **Avatar loading (#22).** A session fails if an explicit avatar cannot be resolved or loaded. Empty and `default` selections retain their fallback behavior.
- **Polling (#23).** `/is_speaking` has a separate limit of 300 requests per minute per IP. Excess polls return HTTP 429. The shared visitor limit still defaults to 30 per minute per IP. Setting `--visitor-rate-limit=0` disables both.
- **wav2lipLS inference (#24).** Checkpoint tensors determine the effective face size even when it differs from `FACE_SIZE`. The worker resizes compatible 256px crops in memory to match the published checkpoint's 192px weights.
- **Console (#31).** The console hides the channel avatar selector when editing is disabled.
- **Cloud database (#33).** Initialization and image preparation now use locking and check database state. Incomplete installations can stop with an error even when initialization is immediate.
- **Admin passwords (#35).** Migration `0012` adds `admins.token_epoch`. Every successful password change increments it, even with JWT revocation off.
- **Video uploads.** Custom upload clients must submit exactly one `video` field per training or motion request.

#### Opt-in defaults

| Setting | Behavior when disabled or unset |
|---|---|
| `audio_only` | Defaults to `false`, including for legacy snapshots. Video channels and raw `/offer` still require an avatar worker. |
| `--require-session-token` | Off. Visitor controls still accept a session ID alone. |
| `MYNAH_WORKER_BIND` | Supported gRPC workers listen on `[::]` and EdgeTTS on `0.0.0.0`. |
| `MYNAH_MUSETALK_BAKE_ROOT` | Bake paths remain unrestricted by a root directory. |
| [Bootstrap SHA-256 pins](deploy/cloud/README.md#optional-sha-256-verification) | Verification is off by default. Pin cored, presets, Miniconda and Ollama individually. |
| `--allow-channel-avatar-edit` | Off. The channel PATCH endpoint ignores `avatar`. |
| `mynahctl prepare-image --defer-db-init` | Off. Image preparation creates the cluster immediately and all clones inherit its PostgreSQL password. |
| `--revoke-admin-tokens-on-password-change` | Off. Existing admin JWTs remain valid until expiry after a password change. |

Enabling [admin token revocation](SECURITY.md#admin-token-revocation) rejects unversioned JWTs. Disabling it during rollback can restore revoked tokens until their original expiry.

### Known issues

- The `avatartrain` CI smoke test can send its first request before the worker is ready. The fixed `sleep 1` makes the test flaky. A workflow fix is pending.
- The published `wav2lipls-256.pth` runs at an effective face size of 192px (#24).

## v0.1.0 — first full open-source release

Everything ships in one Apache-2.0 repository — the former enterprise overlay
(avatar training, voice cloning, motion skeletons, idle baking, RAG reranking)
is merged in with no feature wall.

### Engine
- Realtime WebRTC digital-human core (`cored`): frame-grid pacing, barge-in,
  VP8/H.264 + Opus, idle-local replay.
- Pluggable engines behind gRPC/HTTP contracts: FlashHead (default) and
  wav2lipLS avatar engines; SenseVoice ASR; any OpenAI-compatible TTS/LLM;
  Dify/Coze chat adapters.
- Semantic turn-taking with the bundled Smart Turn v3.2 audio end-of-turn
  model (BSD-2, 32MB ONNX, in-repo).

### Avatar pipeline
- **Avatar training from a video**: frame sampling + MediaPipe scoring picks
  the best speaking base (closed mouth / frontal / sharp); artifact becomes a
  selectable likeness (`trained:<id>`) driving the live cond_image.
- **Idle baking**: FlashHead neutral render → LivePortrait motion transfer →
  cored-replayable idle loop, with a deterministic flat cache for instant
  re-selection; hot idle swap on the live engine.
- **Motion-skeleton library**: extract reusable driving templates (.pkl) from
  uploaded videos.
- Consent-gated uploads throughout; see `docs/compliance.md`.

### Voice
- Voice cloning through the reference TTS stack (upstream vLLM-omni +
  Qwen3-TTS CustomVoice); contract documented in
  `docs/api/tts-voice-contract.md`; per-voice seed pinning.

### Control plane
- Admin console (React, no build step): dashboard, KB/RAG with optional
  cross-encoder reranking, playground (chat + live avatar debug), publish
  management (channels with token/domain/CIDR access + concurrency caps),
  avatar & voice studio, session monitor.
- Config center with three-layer merge and hot apply.

### Ops & security
- Setup wizard (one-click component install, CN-mirror-aware) + docker-compose
  stack; TTS provisioning now installs and launches vLLM-omni end to end.
- Per-IP rate limiting on visitor endpoints (`--visitor-rate-limit`);
  SECURITY.md deployment guidance.
- CI: Go build/vet/test + Python compile checks + training-worker contract
  smoke test.
