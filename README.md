<div align="center">

<img src="assets/brand/mynah-lockup.png" alt="Mynah" width="520">


**Open-source digital humans, ready to deploy.**

<img src="assets/demo/mynah-demo.gif" alt="Mynah demo" width="800">

<sub>Realtime voice conversation on a published channel: ask, it answers with lip-synced video; interrupt it any time.</sub>

<img src="assets/demo/mynah-luna-demo.gif" alt="Mynah FlashHead demo (Luna)" width="640">

<sub>FlashHead with the built-in <b>Luna</b> half-body preset: one portrait, the whole head is rendered by the engine and pasted back onto a head-to-waist canvas; idle breathing and gesture clips (shy, laugh, shake, wink) are baked from the same canvas, and the <b>instinct layer</b> picks a gesture while the brain is still composing. Ships as a built-in preset; publish it as a channel from the console.</sub>

A self-hosted digital human you can actually hand to a customer: realtime voice
conversation, admin console, knowledge base, channel publishing — all open source.
One GPU, or none.

Stream a talking avatar over WebRTC — voice in, lip-synced video out — with
swappable avatar / TTS / ASR / LLM engines, avatar training from a video,
voice cloning, and an optional setup wizard.

[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
[![Avatar engine](https://img.shields.io/badge/avatar-FlashHead%20(Apache--2.0)-green)](LICENSING.md)
&nbsp;·&nbsp; [Quickstart](#quickstart) &nbsp;·&nbsp; [Architecture](#architecture) &nbsp;·&nbsp; [Integration API](#integration--api) &nbsp;·&nbsp; [Licensing](LICENSING.md) &nbsp;·&nbsp; [Commercial support](#commercial-support)

</div>

> **2D video** with the default FlashHead avatar engine needs an
> **NVIDIA GPU (4090-class)**; the lighter wav2lipLS profile runs on more
> modest GPUs. **One avatar worker serves one video session at a time** — see
> [Capacity & scaling](#capacity--scaling) before planning a deployment.
> You can use a remote worker or render a VRM avatar in the browser.

---

## What it is

Mynah's Go realtime core (**`cored`**) streams media over **WebRTC**. For
2D video, it receives an offer, opens a bidirectional gRPC session to a Python
avatar worker, feeds it **TTS audio** (from text or an **LLM** chat turn), and
paces the encoded VP8/H.264 + Opus frames back to the browser. Optional **voice
input** (ASR worker) and **semantic turn-taking** (a turn-detector worker that
decides when the user has actually finished speaking) make it a full
voice-to-voice loop. An optional control plane (`--db`) adds an admin API,
config hot-apply, a knowledge base (RAG), and publishable visitor "channels".

It is engine-agnostic by design: avatar, TTS, ASR, LLM and turn-detection are
**pluggable** behind small contracts (a gRPC streaming contract for workers, an
OpenAI-compatible HTTP surface for TTS/LLM). The default engines are chosen to
be **commercially usable** out of the box.

## Highlights

- **Realtime, not rendered video** — the cloud brain answers within ~0.2 s of
  the user's last word and lip-synced video starts under a second; barge-in
  stops it mid-sentence. A bundled audio end-of-turn model (Smart Turn v3.2,
  BSD-2) decides when the user has actually finished speaking. Numbers in
  [Performance](#performance).
- **One portrait, a half-body presenter** — FlashHead renders the whole head
  and pastes it onto a 720×1280 head-to-waist canvas; idle breathing and
  gesture clips (shy, laugh, shake, wink) are baked from the same canvas.
  **Luna** and **Nova** ship as built-in presets; your own portrait takes one
  prepare step.
- **Instinct, not just answers** — an instinct layer picks an expression or
  gesture while the brain is still composing and plays it the moment the reply
  ends. Backed by the Jev cognition model, with a zero-dependency rules
  provider as the offline fallback. See `docs/guide/instinct.md`.
- **Admin console** — avatars, voices, knowledge base (pgvector RAG
  with optional reranking), channel publishing with access control and
  concurrency quotas, an engine pool with a VRAM budget, and a session monitor.
  Changing a video channel's avatar without republishing requires
  `--allow-channel-avatar-edit` (off by default). See [Channels](docs/guide/channels.md).
- **Avatar training from a video** — upload a talking video, the pipeline
  picks the best speaking-base frame (MediaPipe, no InsightFace), and the new
  likeness becomes selectable with a baked living-standby idle loop.
  Consent-gated (see `docs/compliance.md`).
- **Plugs into your stack** — brain options: local LLM, Qwen Realtime
  speech-to-speech, or any **Pipecat** pipeline; avatar / TTS / ASR behind gRPC
  and OpenAI-compatible contracts; Python SDK (`mynah`), `pipecat-ai-mynah`,
  and a DeepSeek Harness plugin.
- **Commercially-clean defaults** — FlashHead (Apache-2.0) and MuseTalk 1.5
  (MIT) avatar engines, a self-trained wav2lipLS lightweight profile. See
  [LICENSING.md](LICENSING.md).

## Quickstart

Choose a mode from the repository root. See the [full quickstart](docs/guide/quickstart.md) for setup and verification.

| Mode | Avatar worker | PostgreSQL | Browser result |
|---|---|---|---|
| 2D visitor (`web/user`) | Required, local or remote | Optional for direct sessions | Lip-synced WebRTC video and audio |
| Browser-only VRM preview (`web/vrm-demo`) | None | None | Local mouth animation, no server session |
| Live VRM (`web/vrm-demo`) | None | Required, with pgvector | A published `audio_only` channel plays WebRTC audio |

**2D visitor.** On Linux with Git, Docker Compose v2, OpenSSL 1.1.1+ and an NVIDIA GPU with CDI, configure a writable absolute `FLASHHEAD_DIR` and the correct `FLASHHEAD_GPU` (often `0`) in `.env`. Keep the other required paths populated.

```bash
cd deploy/compose
test -f .env || cp .env.example .env
"${EDITOR:-vi}" .env
bash init-dev-tls.sh
bash setup-flashhead.sh --compose
docker compose up -d --build cored flashhead
docker compose logs -f cored
```

For a remote worker, set `AVATAR_ADDR`, skip the GPU and FlashHead steps and run `docker compose up -d --build cored`. After `cored listening`, open [dev HTTPS](https://localhost:8455/) (self-signed), disable **语音对话**, click **开始连接**, select **Echo 复读** and send text. EdgeTTS needs internet. Chat needs an LLM, and voice input also needs a separate ASR worker. Dev Compose includes neither a database nor an admin console.

The optional `python3 deploy/setup/helper.py` wizard handles LLM, TTS and avatar setup. It does not install ASR or prepare TLS. See the [Compose guide](deploy/compose/README.md) for model paths, wav2lipLS and production deployment.

**Browser-only VRM preview.** With Python 3 and a WebGL 2 browser that can reach jsDelivr, serve the lab locally.

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

Open [the preview](http://127.0.0.1:8000/) and click **Play demo**. Pip's mouth moves with the pulses. No cored or server GPU is needed.

**Live VRM.** Use Go 1.26, a TTS endpoint and a dedicated database DSN in `DATABASE_URL`. An unused dynamic pool range allows startup with zero avatar workers.

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --tts http://127.0.0.1:8091 --voice en-US-AriaNeural --stun= --ice-tcp 127.0.0.1:8444
```

[Publish an `audio_only` channel](web/vrm-demo/README.md#live-replies) with slug `avatar-lab` via the admin API. Open [the live lab](http://127.0.0.1:8020/?slug=avatar-lab), click **Connect**, then **Speak**. The browser animates the mouth from the incoming speech and sends no microphone or video.

**One-click cloud image (single-node trial).** On AutoDL, start a 24 GB
instance from the [Mynah community image](https://www.codewithgpu.com/i/honwee/mynah/Mynah), run
`~/mynah/mynahctl start`, open an SSH tunnel — see
[Cloud images](https://honwee.github.io/mynah/guide/cloud-images).

## Requirements & expectations

**2D video requirements** (all figures measured on an RTX 4090
host, steady state per worker; the console recomputes capacity from your GPU):

| profile | avatar engine | VRAM | fits on |
|---|---|---|---|
| **Lightest** | wav2lipLS ≈ **2 GB** + ASR 1.4 GB, EdgeTTS 0 | ≈ 3.5 GB | any 6 GB card (RTX 2060 / 3050 / 4060 class) |
| Quality | FlashHead ≈ 6.6 GB *or* MuseTalk 1.5 ≈ 7.7 GB, + ASR | ≈ 8–9 GB | 12 GB card (RTX 3060 12G / 4070) — one live session |
| Pool | 2 × MuseTalk + ASR | ≈ 17 GB | 24 GB card (3090 / 4090) — 2 concurrent video sessions |
| **No local GPU** | remote avatar worker + cloud LLM/TTS | 0 locally | laptop / VPS runs `cored` + console |

For wav2lipLS, keep `FACE_SIZE=256` so [setup](deploy/compose/README.md#alternative-avatar-engine-wav2lipls-opt-in-profile)
downloads [wav2lipls-256.pth](https://github.com/honwee/mynah/releases/download/v0.1.0/wav2lipls-256.pth).
The worker logs an override to **192px** for this file. Supply a baked avatar
with 192px face crops or 256px crops, which the worker downsizes in memory.
Get the **384** checkpoint from the community group or mynah@au56.com.

- **TTS**: EdgeTTS (default) uses no GPU; Qwen3-TTS via vLLM-omni needs ~3 GB
  more and enables voice cloning.
- **Network / mirrors**: defaults are **China-friendly** — model downloads use
  `HF_ENDPOINT=https://hf-mirror.com` and ModelScope for ASR. Outside CN, set
  `HF_ENDPOINT=https://huggingface.co` (everything is overridable per script).
- **Host**: Docker 25+ / Compose v2, NVIDIA driver + `nvidia-container-toolkit`
  (CDI). No Docker (AutoDL / UCloud style containers)? See `deploy/cloud/`.

## Capacity & scaling

**Each video session holds one avatar worker**, including while idle. The
admin avatar playground shares the same pool. `cored` dispatches each session
to a free worker that matches the avatar's engine, or any free worker if the
avatar has no engine binding. If none is available, the visitor offer returns HTTP 503.

Choose one way to configure the pool. With a fixed list such as
`--worker 127.0.0.1:9414,127.0.0.1:9415`, `cored` waits for each worker at
startup. A dynamic pool (`--worker-pool 127.0.0.1:9414-9419`) can start
empty. `cored` probes the port range as workers join or leave.

**Video and audio-only channels** both enforce `max_concurrent` (HTTP 429
when full). Only enabled video channels count against the pool's total and per-engine
quotas. [Audio-only channels](docs/guide/channels.md) can serve live VRM
replies with zero avatar workers. They still need `cored`, PostgreSQL and a
speech provider. Per-IP request limits (`--visitor-rate-limit`) apply
separately. See [SECURITY.md](SECURITY.md) before public deployment.

## Architecture

<img src="assets/diagrams/architecture-layers.png" alt="Mynah architecture: clients, realtime core, brains / instinct / engines, control plane, storage and GPU workers" width="820">

Layers with one contract between each pair (full write-up: [docs → Architecture](https://honwee.github.io/mynah/guide/architecture)):

```
            Browser (WebRTC: video+audio, DataChannel)
                 │  /offer  /human  /interrupt_talk
                 ▼
   ┌─────────────────────────────┐        ┌──────────────────────────────┐
   │  cored  (Go realtime core)  │  gRPC  │  Python workers              │
   │  WebRTC ⇄ session ⇄ pacing  │◀──────▶│  • avatar  (FlashHead/…)     │
   │  TTS · LLM · RAG · turn FSM │ stream │  • asr     (SenseVoice)      │
   └──────────────┬──────────────┘        │  • turn    (Smart Turn, audio)│
                  │ same process (--db)   └──────────────────────────────┘
                  ▼
   ┌─────────────────────────────┐        host-native (OpenAI-compatible):
   │  control plane (admin API)  │            TTS · ollama LLM · Postgres
   │  config · KB/RAG · channels │
   └─────────────────────────────┘
```

| Area | Package(s) | Role |
|---|---|---|
| Realtime core | `internal/session`, `internal/rtc`, `internal/mediaenc` | WebRTC peers, gRPC stream pacing, VP8/H.264/Opus encode, turn-taking FSM |
| Data plane | `internal/signaling` | Visitor HTTP: `/offer`, `/human`, `/interrupt_talk`, channels |
| Control plane | `internal/control`, `internal/store`, `internal/channel` | Admin API, config hot-apply, KB/RAG, publishable channels (needs `--db`) |
| Brains | `internal/llm` + `internal/tts` (local), `internal/qwenrt` (Qwen realtime), `internal/pipecatrt` (Pipecat bot) | Three interchangeable conversation brains behind one event surface |
| Instinct | `internal/instinct` | System One layer: rules or Jev picks a gesture clip while the brain talks; gated, paced, falls back |
| Providers | `internal/rag`, `internal/asrclient`, `internal/turnclient`, `internal/engineclient` | Pluggable RAG/ASR/turn/avatar clients |
| Feature extensions | `internal/{training,voiceclone,motion,avatarbake,rerank}` | Avatar training, voice clone, motion skeletons, idle + gesture bakes, RAG rerank |
| Avatars | `internal/avatarcatalog`, `workers/avatar/halfbody.py` | Built-in presets (incl. half-body FlashHead paste-back), per-avatar idle/gesture material |
| Assembly seam | `core/` | Interfaces (`AuthProvider`, `Reranker`, `AdminExtension`, …) for composing builds |
| Assembly / entry | `app/`, `cmd/cored` | Flag parsing, wiring, `app.Main(app.Options{...})` |
| Workers | `workers/{avatar,asr,turn,avatartrain,rerank}` | Python inference engines behind the gRPC/HTTP contracts |
| Contracts | `proto/{avatarengine,turn,asr}/v1` | gRPC service definitions (generated into `gen/`) |

## Performance

Measured on the public demo host (one RTX 4090, Qwen realtime brain, two engine workers online), 2026-10-11. Replaying a baked idle loop in cored saves avatar inference between turns.

| Metric | MuseTalk 1.5 (512) | FlashHead half-body (720×1280) |
|---|---|---|
| Turn end → first reply audio (cloud brain) | 1–170 ms | 1–170 ms |
| Turn end → first lip-synced audio from the engine | 0.40–0.72 s | 0.86–1.15 s |
| Engine: audio arrival → first frame (compute) | 0.32–0.55 s (0.24–0.48 s) | 0.79–0.90 s (0.62–0.76 s) |
| Local brain (LLM + EdgeTTS): request → first audio / first frame | 0.37–0.52 s / 0.73–1.07 s | — |
| Instinct decision (Jev via proxy / rules) | 0.4–0.85 s / 0 ms | same |
| Packet loss recovery (viewer PLI → keyframe) | ≤ 0.5 s | ≤ 0.5 s |
| VRAM, worker resident | 7.6 GB | 6.4 GB |

<img src="assets/diagrams/voice-turn.png" alt="One voice turn in Mynah" width="820">

## Integration / API

Standalone `cored` serves the visitor API over HTTP `:8020` by default.
Set `--tls-listen` to add HTTPS. The default HTTP/HTTPS ports are `8050`/`8455`
in dev Compose and `8020`/`8443` in full Compose. Both mount `tls/` read-only,
so [prepare the certificate and key](docs/guide/deploy.md) on the host before startup.

For the standard video page at `/channel/{slug}` or the browser SDK, see
[Embed](docs/guide/embed.md). Channel routes require `--db`.

| Request | JSON body | Purpose |
|---|---|---|
| `POST /offer` | `{"sdp":"…","type":"offer"}` | Start a direct WebRTC session |
| `POST /channel/offer` | `{"sdp":"…","type":"offer","slug":"sales","token":"…"}` | Join a published channel. Include `token` only for token-based admission |
| `GET /channel/{slug}/config` | — | Read public display settings, including `audio_only` |

Successful offers and config reads return **top-level JSON**. Both offer
routes return an answer like this when `--require-session-token` is enabled.

```json
{"sdp":"…","type":"answer","sessionid":"100001","session_token":"…"}
```

By default the flag is off, the answer omits `session_token`, and controls
use `sessionid` alone. When enabled, send both fields in the JSON body of
**all five controls** below. Missing or invalid credentials return HTTP 401.
Neither the channel `token` nor an admin JWT can replace `session_token`.

| POST control | Additional fields and behavior |
|---|---|
| `/human` | `text`, `type` (`echo` to read aloud or `chat` to ask the brain), optional `interrupt` |
| `/interrupt_talk` | None. Cancel the current turn |
| `/is_speaking` | None. Read the boolean in `data` |
| `/action` | `action`, e.g. `"wave"` if the video avatar has that clip |
| `/set_audiotype` | None. This compatibility placeholder accepts an empty body when enforcement is off |

For example, with enforcement on, post
`{"sessionid":"100001","session_token":"…","type":"echo","text":"Hello"}`
to `/human`. Controls wrap results in JSON. This call returns
`{"code":0,"data":null}` on success. Application errors use `{"code":-1,"msg":"…"}`.

With `--db`, use an admin bearer token for the [Admin API](docs/api/admin-api.md).
To change a video channel's avatar via `PATCH /api/v1/channels/{id}`, first
check that `GET /api/v1/features` returns `data.features.channel_avatar_edit`
set to `true`. Otherwise PATCH ignores `avatar`. Switching engines on an
enabled channel triggers a quota check. Send `{"avatar":""}` to clear the
binding and follow the global choice. Changes affect new sessions only.

### Pluggable engines (gRPC worker contracts)

Each worker speaks one streaming contract, so you can swap implementations:

- **`AvatarEngine`** (`proto/avatarengine/v1`) — `Session(stream ClientFrame) → stream ServerFrame)`: audio chunks in, encoded video+audio frames out, plus `Interrupt` / `Ready` / `Stats`. FlashHead and wav2lipLS both implement it.
- **`AsrEngine`** (`proto/asr/v1`) — audio packets in, `VadEvent` + `Transcript` (+ the utterance's `UtteranceAudio` for the turn detector) out.
- **`TurnDetector`** (`proto/turn/v1`) — `Predict(audio_pcm) → {eot_prob, end_of_turn}`. The reference worker is **Smart Turn v3.2** (Pipecat, BSD-2), bundled in-repo.

TTS and LLM are **OpenAI-compatible HTTP** (`/v1/audio/speech`, `/v1/chat/completions`),
so any compatible server or cloud endpoint drops in via config / `.env`.

#### Adaption (optional)

Select **Adaption** (`adaption`) under **Settings → Chat Model**. The default
remains `openai`. Use your own Adaption account and supply its key through
`ADAPTION_API_KEY` in the `cored` process environment. In containers, pass the
variable to the service. Leave `api_key` blank, since a configured key takes
precedence. Blank `base_url` and `model` use `https://api.prod.adaptionlabs.ai/api/v1`
and `glm-5.3-flash`. Only override the endpoint with one you trust. When
switching via a partial [admin API](docs/api/admin-api.md) PUT, explicitly
clear all three fields to avoid reusing the previous provider's settings.

Mynah always sends `reasoning_effort="low"` and sets a minimum budget of 1,024
tokens for reasoning and the reply. To raise this budget, increase the
Adaption-only `llm.max_tokens` setting in admin config. Only reply content is
spoken. Short replies took about 1.2–4.5 seconds in spot checks.
SSE streaming (`llm.stream`) was tested with a mock only. Time to first token
and real-time voice performance are unverified. Check Adaption's plan terms
before use. Reports of free-plan limits on output or export are unconfirmed.

## Commercial use & licensing

Mynah's own code is **Apache-2.0** ([LICENSE](LICENSE)). **The bundled
default avatar engines are usable commercially** — FlashHead is Apache-2.0,
wav2lipLS runs self-trained weights, and the only non-commercial engine (classic
Rudrabha Wav2Lip) has been removed. Full per-component provenance, caveats, and
the two items to verify for your deployment are in **[LICENSING.md](LICENSING.md)**.

If you clone real people's likenesses or voices, read
**[docs/compliance.md](docs/compliance.md)** — the training/cloning endpoints
are consent-gated by design, and deep-synthesis deployments are regulated in
most jurisdictions.

## Everything included, still composable

The full feature set — avatar training, idle baking, voice cloning, motion
skeletons, RAG reranking — ships in this one repository under Apache-2.0.
There is no paid edition and no feature wall. The assembly seam (`core/`
interfaces + `app.Main(app.Options{})`) remains public API: a distribution can
still compose a narrower build (drop an extension from `cmd/cored`, ship a
tighter `FeatureGate`) or inject richer implementations (SSO auth, custom
rerankers) without patching sources.

## Commercial support

Mynah is free and Apache-2.0, and will stay that way. If your company
wants help going to production, we offer paid engagements:

- **Deployment & tuning** — capacity planning, multi-GPU topologies, latency
  tuning for your hardware.
- **Custom avatars & voices** — production-quality likeness pipelines beyond
  the built-in trainer.
- **Integration & feature work** — bespoke engines, platform integrations,
  priority fixes.
- **Hosted / managed** — we run it, you embed it.

Write to **mynah@au56.com**, or open an issue with the `commercial` label.

## Repository layout

```
app/            assembly + flags (app.Main seam)
cmd/cored/      binary entry point (registers the full feature set)
core/           assembly interfaces (compose narrower builds here)
internal/       realtime core, signaling, control plane, providers, features
proto/  gen/    gRPC contracts + generated stubs
web/            visitor widget (web/user) + admin console (web/admin)
workers/        Python engines (avatar / asr / turn / avatartrain / rerank)
deploy/compose/ docker-compose dev/prod stack  (+ README)
deploy/setup/   first-run setup wizard (helper.py + scripts)
tools/probes/   headless acceptance probes (not shipped)
docs/           API contracts, compliance guide
```

## License

Apache-2.0 — see [LICENSE](LICENSE) and [LICENSING.md](LICENSING.md).

## Acknowledgments

Thanks to the [LINUX DO](https://linux.do) community for the early feedback and support.
