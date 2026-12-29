# Browser VRM avatar · milestone 1

**Decision.** A browser can parse a rig, render it and animate its mouth from
local audio without an avatar worker. The next experiment is to get a real
reply through WebRTC with an empty avatar pool. Stop and reassess if that
fails before investing in assets, publishing or more realistic speech.

本阶段只验证浏览器本地渲染和音频驱动口型。演示不需要数字人服务端 GPU。
真实会话的无 worker 音频链路、中文口型质量和十路并发仍待验证。

## Boundary and signal path

`web/vrm-demo/` is a static sibling of the visitor, admin and SDK trees.
See `web/vrm-demo/README.md` for the launch command and manual checks.
The default static root in `app/app.go` is `web/user`. Keeping the experiment
outside it avoids a Go route, a visitor-page change and an SDK rebuild.
The page makes no offer, sends no media and starts no inference services.
Only static files and pinned modules are fetched. Rendering uses the visitor's
WebGL 2 device, which may fall back to software.

- `audio.mjs` starts Web Audio on user action. A looping synthesized buffer,
  a decoded local audio file or a microphone stream feeds one `AnalyserNode`.
  Files and demo pulses play through that graph. The microphone is never
  monitored through speakers. Stop, source changes and playback end disconnect
  the source, release mic tracks and reset the next pose to closed.
- `visemes.mjs` computes RMS and sums linear spectral power from a 1,024-sample
  window. Band edges are 100, 400, 625, 950, 1550, 2250 and 3500 Hz. A gate
  closes below or at 0.01 RMS. A square-root curve reaches full opening at
  0.12 RMS. The geometric mean of each pair of bands scores a vowel. The five
  scores share the opening budget, with `aa` as the fallback for no pair.
  The remaining weight is `closed`. Exponential smoothing uses elapsed time
  with 32 ms attack and 45 ms release, snapping to rest below 1% on silence.
- `avatar.mjs` applies expressions before `vrm.update` and frame submission.
  The [three-vrm loader](https://github.com/pixiv/three-vrm/blob/v3.4.2/packages/three-vrm-core/src/expressions/VRMExpressionLoaderPlugin.ts)
  normalizes legacy VRM presets. Missing expressions can use matching raw
  glTF morphs, ignoring case and optional `Fcl_MTH_` or `viseme_` prefixes.
  Unmapped opening goes to `jawOpen` / `mouthOpen` or the first available
  vowel. With no targets the model is view-only. Reset returns to Pip, whose
  mouth geometry changes width, height and curvature in `placeholder.mjs`.
  Blink and gentle head or body motion run independently of speech.

| VRM 1 | VRM 0.x | Paired bands (Hz) | Demo peaks (Hz) |
| --- | --- | --- | --- |
| aa | A | 625–950 and 950–1550 | 750, 1250 |
| ih | I | 100–400 and 2250–3500 | 250, 2500 |
| ou | U | 100–400 and 625–950 | 250, 750 |
| ee | E | 400–625 and 1550–2250 | 500, 2000 |
| oh | O | 400–625 and 950–1550 | 500, 1125 |

This is a signal-response check. The tones deliberately exercise the mapping.
Background noise, consonants and differences between speakers can produce
incorrect shapes. The meters show commanded weights. A binary expression or
a poorly bound model can move differently.

## Where a worker-free reply would fit

The current [voice turn](/guide/architecture) has two dependencies that a
browser-only change cannot remove.

1. `web/user/channel.html` and `web/sdk/src/mynah.js` negotiate audio, video and
   a DataChannel via `/channel/offer`. The raw visitor page also uses `/offer`.
   The channel handler checks access and reserves capacity in
   `internal/signaling/server.go`. Both paths reach `Manager.create` in
   `internal/session/session.go`. It calls
   `acquireWorker` and opens `AvatarEngine.Session` before answering. An empty
   dynamic pool can boot, but offers fail with 503. Local idle replay still
   reserves a worker.
2. Local `Speak` / `Chat`, Qwen and Pipecat paths in `session.go`, `qwen.go`
   and `cloudvad.go` feed 16 kHz mono float32 PCM to the bidirectional stream
   defined by `proto/avatarengine/v1/avatarengine.proto`. The worker encodes
   video **and Opus**. Despite its field name, the returned
   `AudioFrame.pcm_f32le_16k` carries encoded packets. On `Ready`, `recvLoop`
   starts audio and video pacers with a two-party gate. The Go
   `internal/mediaenc/audio.go` pacer expects 20 ms Opus packets.

For the **next** milestone, start with one explicitly configured audio session.

- Select the browser renderer from trusted session configuration **before**
  worker acquisition. Keep channel authorization, reservation, release, turn
  handling, mic uplink and DataChannel events. Omit the video transceiver and
  video track in `internal/rtc/peer.go`, all engine RPCs, idle replay and PLI.
- Route reply PCM to a CPU Opus encoder and an audio-only pacer with
  `NewGate(1)` and a real silence packet. Validate the encoder against the
  current `CGO_ENABLED=0` cored image. Start greetings on audio readiness,
  derive speaking end from queue drain and revisit the 800 ms subtitle offset.
  On interrupt, cancel generation, discard stale PCM and flush queued packets.
- In `pc.ontrack`, feed the **remote reply** audio track through
  `new MediaStream([event.track])` to the same analyser and a single playback
  destination. Avoid duplicate playback from the current video element.
  Keep the visitor mic separate. Clear the mouth on interruption and teardown.
- Once a full turn works with no worker, freeze the mode in the channel
  snapshot. Exclude those channels from avatar preload and worker demand in
  `internal/control/quota.go` while retaining visitor concurrency caps.
  Leave the existing video path available for 2D sessions.

## Evidence and acceptance

Headless Chromium 140 with SwiftShader rendered Pip and temporary generated
VRM 0, VRM 1, GLB and embedded glTF fixtures. Browser checks observed changing
mesh influences and closure, exercised synthetic audio, a generated WAV,
a simulated mic, Stop, denied permission, invalid inputs and CDN failure.
The browser proxy blocked direct CDN requests. All six jsDelivr files matched
the pinned npm files byte-for-byte when fetched separately. The checks used
those local copies, including the README's loopback alternative.
No third-party avatar was tested.

Two 18-second foreground runs at 1330 × 810 with the generated VRM 1 fixture
averaged **7.3 and 9.2 FPS**. All one-second windows fell below 24 FPS.
The longest frame gap was 390 ms. The page reported **102 and 101 ms P95**
over 12 detected synthetic openings per run. In five separate Stop trials
the first subsequent render had zero vowel influences after 52, 320, 81,
96 and 148 ms. One exceeded 250 ms even before accounting for display latency.
These are software-renderer observations. They do not establish performance
on a target desktop.

`demo.mjs` displays submitted FPS, waveform, RMS in dBFS and all six weights.
For the demo only, `audio.mjs` schedules pulses 900 ms apart. At each crossing
to at least 25% total opening, the page subtracts the scheduled onset from
`AudioContext.currentTime` after rendering. It shows the nearest-rank P95 of
the last 50 observed edges or fewer. Missed pulses, speaker buffering, GPU
completion, display scanout and perceived phoneme alignment are outside this
estimate. Mic and file inputs lack a scheduled reference.

| Target | Acceptance measurement | Status |
| --- | --- | --- |
| Zero server avatar GPU | Run with no avatar workers. Check worker leases, RPCs and server GPU process memory through speech and interrupt. | Zero by construction for static demo. Live session unverified. |
| ≥24 FPS in ≥95% of seconds, no freeze >500 ms | Count foreground frames in fixed one-second windows and record maximum frame gap in desktop Chrome and Edge on declared hardware. | Software run below target. Hardware pending. |
| Mouth sync P95 ≤120 ms | Capture speaker output and visible mouth on one timebase. Pair annotated speech and mouth onsets, report P95 absolute offsets and missed events. | Synthetic estimate only. |
| Interrupt ≤250 ms | From interrupt to the later of audible silence and visible closure, using the same capture. Repeat during queued speech. | 4/5 local Stop frames within 250 ms. Live barge-in pending. |
| Cold visible P95 ≤5 s, model ≤8 MB | Repeat uncached loads at 20 Mbps, recording navigation to first visible model frame and transferred model bytes. | Pending hosted, cleared model. File picking bypasses transfer. |
| 10 concurrent sessions, ≥99% connect | Repeat batches of ten through at least 100 attempts. Count connections with playable replies and verify zero avatar leases during overlap. | Pending audio branch. |
| ≥80% rate mouth naturalness ≥4/5 | Ten raters, at least 30 Chinese utterances spanning lip closures, rounding, fast changes, digits, mixed English, long turns and interruptions. | Pending speech evaluation. |
| ≥30% lower cost per successful session minute | Compare matched workloads including ASR, LLM, TTS, CPU, GPU and transport. | Pending. Browser rendering alone gives no cost figure. |

## Licenses and limits

Pip and the synthetic signal are code-generated under the repo's Apache-2.0
license. The import map pins [Three.js 0.180.0 and addons (MIT)](https://github.com/mrdoob/three.js/blob/r180/LICENSE)
and [@pixiv/three-vrm 3.4.2 (MIT)](https://github.com/pixiv/three-vrm/blob/v3.4.2/LICENSE).
No libraries or model binaries are vendored. Retain license notices if bundling
later. CDN availability and trust are runtime dependencies.

Load only trusted, self-contained files. The demo blocks external glTF
resources and decodes files in memory. It provides no production asset
validation, rights checks or protection against extraction. Users are
responsible for rights and consent for every model and audio file they load.
External character sources are unverified. Before distribution, check model,
texture and likeness rights, including browser redistribution. Defer any
Humanoit GLB import work until upstream rights are cleared, then check facial
bindings and material fidelity separately. Prioritize the empty-pool reply,
desktop profiling, Chinese viseme evaluation and concurrency test first.
