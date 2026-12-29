# Browser VRM avatar

**Milestone 1** established local browser rendering and audio-driven mouth
movement. [Milestone 2](#milestone-2-replies) adds an opt-in WebRTC reply
path that works with an empty avatar worker pool. The default visitor path
continues to use a 2D worker. [Milestone 3](#milestone-3) profiles browser
timing, exercises Mandarin mouth shapes and bounds cloud reply backpressure.

第一阶段验证了本地渲染和音频驱动口型。第二阶段通过显式配置的频道，在数字人
工作池为空时验证了合成音频的 WebRTC 回复。中文口型质量和真机端到端延迟仍待验证。

## Milestone 1 · local rendering

`web/vrm-demo/` is a static sibling of the visitor, admin and SDK trees.
See `web/vrm-demo/README.md` for the launch command and manual checks.
The default static root in `app/app.go` is `web/user`. Keeping the experiment
outside it avoids a Go route, a visitor-page change and an SDK rebuild.
In local mode the page makes no offer, sends no media and starts no inference services.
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

## The existing 2D reply path

The default 2D [voice turn](/guide/architecture) has two dependencies that a
browser-only change cannot remove.

1. `web/user/channel.html` and `web/sdk/src/mynah.js` negotiate audio, video and
   a DataChannel via `/channel/offer`. The raw visitor page also uses `/offer`.
   The channel handler checks access and reserves capacity in
   `internal/signaling/server.go`. Both paths reach `Manager.create` in
   `internal/session/session.go`. It calls
   `acquireWorker` and opens `AvatarEngine.Session` before answering. An empty
   dynamic pool can boot, but worker-backed offers fail with 503. Local idle replay still
   reserves a worker.
2. Local `Speak` / `Chat`, Qwen and Pipecat paths in `session.go`, `qwen.go`
   and `cloudvad.go` feed 16 kHz mono float32 PCM to the bidirectional stream
   defined by `proto/avatarengine/v1/avatarengine.proto`. The worker encodes
   video **and Opus**. Despite its field name, the returned
   `AudioFrame.pcm_f32le_16k` carries encoded packets. On `Ready`, `recvLoop`
   starts audio and video pacers with a two-party gate. The Go
   `internal/mediaenc/audio.go` pacer expects 20 ms Opus packets.

The [audio-only channel](#milestone-2-replies) keeps the existing
visitor admission checks and branches before worker acquisition.

## Milestone 1 evidence and acceptance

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
| Zero server avatar GPU | Run with no avatar workers. Check worker leases, RPCs and server GPU process memory through speech and interrupt. | Zero by construction for static demo. Empty-pool test below. |
| ≥24 FPS in ≥95% of seconds, no freeze >500 ms | Count foreground frames in fixed one-second windows and record maximum frame gap in desktop Chrome and Edge on declared hardware. | Software run below target. Hardware pending. |
| Mouth sync P95 ≤120 ms | Capture speaker output and visible mouth on one timebase. Pair annotated speech and mouth onsets, report P95 absolute offsets and missed events. | Software probe above target. Physical capture pending. |
| Interrupt ≤250 ms | From interrupt to the later of audible silence and visible closure, using the same capture. Repeat during queued speech. | Variable on software rendering. Live barge-in pending. |
| Cold visible P95 ≤5 s, model ≤8 MB | Repeat uncached loads at 20 Mbps, recording navigation to first visible model frame and transferred model bytes. | Pending hosted, cleared model. File picking bypasses transfer. |
| 10 concurrent sessions, ≥99% connect | Repeat batches of ten through at least 100 attempts. Count connections with playable replies and verify zero avatar leases during overlap. | Local test below. |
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
bindings and material fidelity separately. Desktop profiling and Chinese viseme
evaluation remain open.

<a id="milestone-2-replies"></a>

## Milestone 2 · worker-free WebRTC replies

### Channel boundary

Use the authenticated `POST /api/v1/channels` API with `"audio_only": true`.
The published JSON snapshot and versioned client bundle freeze the mode.
Republish preserves it. Switch modes with a fresh offer to a different
channel. Omitted or false, including all old snapshots, uses a 2D worker.
Raw `/offer` also requires a worker. Visitor JSON, SDP, the global avatar
and pool availability cannot opt a call in.

Audio-only channels have no worker avatar and consume no pool or engine
quota. The console excludes them from worker totals, swaps and preload.
Channel access checks, per-IP limits and transactional `max_concurrent`
reservation and release still apply. Use a database and a dynamic
`--worker-pool` range for empty-pool startup. Static workers still wait for
health. Speech needs a configured TTS or realtime provider. Chat and mic
input retain their LLM and ASR dependencies as applicable.

`Manager.create` branches before avatar resolution and worker acquisition.
Only the worker path opens the engine stream, configures idle clips and
actions, handles keyframes and starts `recvLoop`. Both paths share the
brain, turn handling, mic and session teardown. Audio-only offers must
receive Opus on one audio section, with optional WebRTC data and no video.
The pacer starts once on connection. A greeting waits for the DataChannel
to open if offered, so the first subtitle can reach it. A client that
never opens its offered channel will miss the greeting. With audio alone,
the greeting starts on connection. Worker greetings still wait for Ready.

### Reply audio and cancellation

Local Speak, sentence-streamed Chat, manual Qwen and cloud Qwen/Pipecat
share one PCM handoff. Workers still receive sequenced little-endian
float32 AudioChunks. On the audio-only path, cored clips and quantizes
16 kHz mono PCM to signed 16-bit samples. It assembles 320-sample frames
across arbitrary chunks, zero-pads the final partial frame and uses
[Pion Opus v0.2.0](https://pkg.go.dev/github.com/pion/opus@v0.2.0#Encoder.EncodeSILK)
for pure-Go wideband SILK. This works with `CGO_ENABLED=0`. Retain the
[MIT notice](https://github.com/pion/opus/blob/v0.2.0/LICENSE) when
redistributing. This encoder lacks a SILK bitrate-control loop.

The single audio pacer uses `NewGate(1)` and sends one 20 ms packet per
tick, advancing the 48 kHz RTP clock by 960. Startup, idle and underruns
use a fixed Opus silence packet. Each reply owns its cancellation context,
codec, partial frame and queue of up to 400 packets (8 seconds). A full
queue blocks the producer until space or cancellation. A long cloud burst
can delay VAD events on the same read loop.

The turn is interruptible during generation. First PCM signals speech
start. Normal speech and subtitle end follow producer completion and
queue drain. Underruns leave the turn active. Replacement, interrupt or
VAD barge-in cancels the old context and detaches its queue. Late PCM
and scheduled subtitles cannot enter the replacement queue. Explicit
interrupt also signals the cloud provider when applicable. Subtitles use
the estimated audio timeline without the worker's 800 ms offset.

The [lab](../../web/vrm-demo/README.md#live-replies) offers receive-only
audio and ordered chat data to `/channel/offer`. A muted audio element
keeps Chromium decoding. Only the remote track feeds the analyser and
one audible Web Audio destination. Interrupt disables the track,
disconnects the source and resets mouth weights. Ordered interruption
events gate reconnection on the next speech start. Stop detaches both
sinks. Local microphone testing remains separate. The production video
visitor and SDK are unchanged.

### Local evidence · 2026-12-29

- **Build and tests.** Go 1.26.12 on Linux/amd64 built all packages with
  default settings and with cgo disabled. Vet and race tests passed both
  on the eight changed packages and across the repository. All 16 Node
  tests passed. Coverage includes
  incompatible offers, legacy worker PCM and teardown, short frames,
  silence, backpressure, delayed cloud events and browser interruption.
- **Empty pool.** Ten batches of ten Go loopback visitors completed
  **100/100** calls. Each batch shared one manager, reached ten live sessions
  and had zero workers. Each visitor decoded a greeting, interrupted queued
  audio during an open HTTP TTS stream, checked cancellation, decoded a
  subsequent Chat reply and released its slot once. The test uses Pion
  peers, synthetic PCM and a stub LLM. It bypasses database admission.
- **Admission and playback.** A separate temporary harness ran the cgo-free
  `cored` binary with an empty dynamic pool, disposable PGlite with pgvector,
  a synthetic HTTP speech service and Chromium 140 on SwiftShader. The
  authenticated publish, greeting, interruption, replay, Stop and reconnect
  worked. The cap of one rejected a second offer with HTTP 429 and the
  ledger cleared after Stop and a switch to local audio. The browser
  reported one receive-only Opus track, 340 packets and zero reported lost
  in the final run. An earlier single-connection database probe was
  inconclusive at release. Both releases passed on retry and with the
  emulator configured for eight connections using default pgx settings.
  Separate handler checks covered authorization, token, domain, IP,
  quota, republish, release after an invalid offer and 503 for raw and
  legacy offers with a visitor-supplied flag.
- **Database caveat.** Forcing pgx `default_query_exec_mode=exec` in the
  emulator caused even a legacy publish to return HTTP 409 (invalid JSON,
  SQLSTATE 22P02). The same probe reproduced this on `main` at `161e8d2`.
- **Encoding cost.** On four virtual CPUs reporting AMD EPYC 9D25, five
  two-second runs with a 500 Hz tone took 238–253 µs per 20 ms frame
  (median 246 µs, about 86.7 kB allocated and 117 allocations per frame).
  At 50 packets/s this extrapolates to 12.3 ms of encoding work per
  speech second, or about 123 ms/s and 43 MB/s of allocations for ten
  continuously speaking streams. This is single-stream benchmark time.
  It excludes pacing, WebRTC, inference and contention.

Repeat the media and concurrency checks from the repository root.

```sh
CGO_ENABLED=0 go test -run '^TestAudioOnlyEmptyPool$' -parallel=10 -count=10 -v ./internal/session
CGO_ENABLED=0 go test -run '^$' -bench '^BenchmarkReplyEncode20ms$' -benchmem -benchtime=2s -count=5 ./internal/mediaenc
node --test web/vrm-demo/*.test.mjs
```

### Mouth timing and limits

The server's 20 ms packet clock and receive jitter buffer affect the
same decoded stream used for playback and animation. For a sustained
full-opening step at 48 kHz, budget one 1,024-sample window (21.3 ms),
the 32 ms exponential attack to 25% opening (−32 ln 0.75 ≈ 9.2 ms) and
one render interval (16.7 ms at 60 FPS, 41.7 ms at 24 FPS). This gives
**about 47 or 72 ms** from available browser audio to a commanded pose.
It assumes steady rendering and strong input. It excludes speaker,
display and scheduling delays and cannot predict P95.

In the Chromium run above, a temporary probe sampled a 512-sample Web
Audio window and Pip's post-render mouth meter at nominal 10 ms intervals
(860 × 810, software rendering, 8 FPS at the final stats sample).
Across seven starts, the first ≥25% opening followed the first RMS >0.05
by 380, 29, 75, 205, 15, 22 and 278 ms. **Nearest-rank P95 was 380 ms,
above 120 ms.** Earlier seven-start runs ranged from 136 to 861 ms at
P95. Five interrupts during long tones took 1–29 ms from click to observed
RMS <0.01 and 129, 9, 121, 109 and 121 ms to the closed meter. No sample
exceeded 0.01 RMS from 100 ms after interrupt through the end of each
observation. A separate five-trial loopback run using a direct manager
harness included a 511 ms closure. Polling and frame stalls affect both
measurements.

**Still open.** Capture audible speech and visible mouth on a single
timebase on target hardware, including VAD and queued interruptions.
Neither the ≤120 ms sync nor the ≤250 ms interrupt target is established.
Real Chinese speech, live Qwen/Pipecat and mic input, WAN behavior,
server GPU telemetry and ten-browser capacity remain unverified. Compare
CPU seconds per speech second, RSS, packet gaps, underruns and cost at
idle, one and ten calls against the worker path with matched providers.

<a id="milestone-3"></a>

## Milestone 3 · timing, Mandarin and concurrent replies

### Lip-sync attribution · 2026-12-29

The seven Milestone 2 samples alone cannot partition the **380 ms** P95.
The old loop took its first audio sample inside the render callback. A slow
frame could therefore delay detection itself or miss a short opening entirely.
`audio.mjs` now samples on an 8 ms main-thread timer and just before rendering.
It advances the envelope once per new `AudioContext.currentTime`, even when
both callbacks run together. Both still suffer main-thread stalls.

The newest 10 ms drive RMS. Retain the unsmoothed 1,024-point spectrum
(46.9 Hz bins at 48 kHz) to distinguish nearby vowel peaks. The release and
attack constants changed from 45/32 to 24/18 ms. For a full-scale step the
continuous attack reaches 25% in **5.2 ms** (−18 ln 0.75), versus 9.2 ms
previously. Actual crossings depend on amplitude, clock granularity and polls.

**Live replay.** A temporary harness served the base and revised lab in turn
from the same cgo-free cored, with an empty dynamic pool, disposable PGlite,
synthetic HTTP TTS and local copies of the pinned modules. Chromium 140,
SwiftShader, 860 × 810, Pip, 44.1 kHz Web Audio, default resolution. Each run
had a greeting, 18 interrupted long tones and a final short reply. One
receive-only Opus track, 809 and 935 packets respectively, zero reported
loss, HTTP 429 at capacity, Stop and both slot releases passed. An earlier
default-pgx trial hit a duplicate prepared statement during release in the
emulator. Both comparison runs used `default_query_exec_mode=cache_describe`.

All 20 starts per run are included, using nearest-rank percentiles. The live
probe polled a separate 512-sample RMS window and the post-render meter every
10 ms nominally. For the audio-clock estimate it also read a 32,768-sample
analyser history at the first positive poll and located the first 512-sample
RMS >0.05 after quiet. The lab recorded the raw and smoothed 25% crossings
and frame submissions. The lab can open before the reference threshold.
These are two different clocks and thresholds.

| Stage · P95 in ms | Base `0e1cd23` | Revised | Revised, reduced resolution |
| --- | ---: | ---: | ---: |
| Received speech-start event → first polled RMS >0.05, wall | 267 | 598 | 499 |
| RMS crossing in audio history → smoothed pose, audio clock | 390.5 | 27.8 | 16.4 |
| Raw target → smoothed pose, wall | 0 | 0 | 0 |
| First pose → first open frame submitted, wall | 3.4 | 786.5 | 180.6 |
| All frame intervals, wall | 294.9 | 294.7 | 197.5 |
| Frame callback through submission, wall | 4.9 | 3.2 | 2.9 |
| First polled RMS >0.05 → open meter, wall, Milestone 2 method | **577** | **720** | **189** |

The live meter P95 **worsened in this pair**. An earlier exploratory run
with the new scheduler measured 490 ms. The pre-audio delay includes event ordering,
transport, buffering and polling. It precedes the meter measurement.
For strong steps the smoother crossed in the same update in 20/20 base and
19/20 revised starts. The old pose and submission were coupled. With
independent analysis, a pose can open and close between two frames.
RMS dropped below 0.01 before the first open submission on 7/20 base and
11/20 revised starts. In five revised trials one to three closed frames
intervened after the first pose, including both slowest starts. The other
15 reached the next frame within 196 ms. Thus the long tail includes audio
gaps and missed render opportunities. The probe cannot identify the source
of each gap or explain each historic sample. The audio clock advanced just
16.07 s in 27.80 s of wall time in the revised run. Click to polled silence
was 2–29 ms and to closed meter 17–218 ms over 18 interrupts. These are
software observations, with no physical speaker, GPU completion or scanout
measurement.

A third 20-start replay used reduced resolution. It also had fewer observed
gaps (2/20) so the entire difference cannot be attributed to rendering.
All three live meter P95s exceeded 120 ms.

**Controlled pulses.** To remove transport and decoding, use the
[lab timing report](../../web/vrm-demo/README.md#profile-mouth-timing).
After Stop, `window.mynahTiming()` retains per-pulse timings, missed periods
and frame statistics. The same browser and viewport ran 20 scheduled local
pulses per setting, with the channel form visible. Both submitted 20/20
openings. Reduced resolution disables antialiasing and caps pixel ratio at
0.7 for a render-load comparison without changing the audio graph.

| P95 in ms, except elapsed time | Default 427 × 628 canvas | `?quality=low` 298 × 439 |
| --- | ---: | ---: |
| Onset → raw target, audio | 50.9 | 30.8 |
| Target → smoothed pose, audio | 11.6 | 29.0 |
| Onset → smoothed pose, audio | 50.9 | 69.4 |
| Pose → frame submission, wall | 176.8 | 110.2 |
| Frame gap, wall | 270.4 | 174.6 |
| Onset → frame submission, audio | 160.1 | 99.3 |
| Elapsed audio / wall seconds | 17.82 / 29.17 | 17.82 / 31.50 |

The smaller canvas improved frame spacing in this run. Even the 99.3 ms
estimate is on a slow virtual audio clock. **Desktop P95 ≤120 ms remains
unverified.** No percentiles in the tables should be added.

### Desktop budget and acceptance

These are design allocations for sustained, strong speech at 44.1 or 48 kHz.
The extra spectrum allowance covers vowel identity while the short RMS
window can start opening earlier.

| Stage from available browser PCM | 60 FPS, ms | 24 FPS, ms |
| --- | ---: | ---: |
| RMS and spectral evidence in parallel, one FFT window | 24 | 24 |
| Analysis scheduling and feature extraction | 10 | 10 |
| Sampled attack to 25% | 10 | 10 |
| Wait for next frame | 17 | 42 |
| Pose update and render submission | 4 | 4 |
| Differential speaker vs display buffering and scanout | 20 | 20 |
| Scheduling margin | 10 | 10 |
| **Total allocation** | **95** | **120** |

RTP pacing, decoding and jitter buffering are upstream of both local sinks.
Measure time to first audio separately. On named desktop GPUs run foreground
Chrome and Edge at fixed viewport, DPR, refresh rate and audio device.
Log `mynahTiming()`, frame counts per second, missed pulses and WebRTC stats.
Repeat with reduced resolution if submission gaps exceed a frame. If the
pose itself is late despite regular frames, profile main-thread stalls and
consider audio-thread analysis. Capture speaker and visible mouth together
on one external timebase, including queued interrupts. Report nearest-rank
P95 absolute offsets and misses against the 120 ms sync and 250 ms interrupt
targets. Budget compliance alone cannot establish either target.

### Mandarin response checks

`visemes.mjs` uses band edges at 100, 400, 625, 875, 1200, 2250, 3500
and 7500 Hz. The split at 1200 Hz helps separate a rounded **o** from
Mandarin **e**. The five VRM targets approximate a/o/e/i/u with
`aa/oh/ee/ih/ou`. For a low first peak and front second peak, **ü** shares
its score between `ou` (65% rounding) and `ih` (35% front). Changing spectra
move continuously between targets. Silence closes the mouth during b/p
gaps. Below 0.06 RMS, murmurs with over 90% of measured power in the lowest
band or friction with over 80% in the highest band also favor closure,
approximating m and f.

Node tests generate PCM, apply a 1,024-point Blackman window and compute
spectral bins with the Goertzel recurrence. All **18/18** vowel checks and
**15/15** original demo checks passed across 44.1, 48 and 96 kHz. At 48 kHz
all four 96 ms crossfades (ai, ei, ao, ou) reached both endpoints and
retained opening through the transition. Three steady closure cues (stop
gap, murmur, friction) exceeded 90% closed after 64 ms of smoothing and
reopened at least 25% after 8 ms of steady a.

These hand-picked signals check the response of the heuristic. Quiet vowels,
noise and other fricatives can confuse it. It cannot distinguish b from p
in silence, anticipate coarticulation or reproduce labiodental contact with
five vowel shapes. Naturalness on Mandarin speakers needs the listening
panel above. For reliable consonant timing, compare against aligned phonemes
or timed TTS visemes with a suitable rig.

### Empty pool and backpressure

The load run used Linux/amd64, four virtual CPUs reporting AMD EPYC 9D25
and Go 1.26.12. Run the first command in isolation. Each batch reports
overlap, wall and process CPU microseconds, percentiles and latency samples.

```sh
CGO_ENABLED=0 go test -run '^TestAudioOnlyEmptyPool$' -parallel=10 -count=10 -v ./internal/session
CGO_ENABLED=0 go test -count=10 -run 'Test(CloudAudioBackpressure|AvailablePCMReservesPaddedTail|ReplyCancelBlockedWriter|AudioOnlyBargeIn|CloudBurstRetainsVAD|ServeLateCancellation)$' ./internal/mediaenc ./internal/session ./internal/qwenrt
node --test web/vrm-demo/*.test.mjs
```

**100/100** Pion visitors decoded a greeting, interrupted Speak and completed
Chat with no workers. The ten Chat intervals in each batch shared **165.7–199.4 ms**
of overlap. Pooling all 100 observations, nearest-rank latency from
`Session.Chat` was **19.8/50.2 ms P50/P95** to the first voiced SILK decode
and **220.1/241.4 ms** to observing both trailing silence and ordered end.
The reader checks ordered start and subtitle events before reading RTP.
An underrun can precede late packets from the interrupted turn. Comparing
against the deterministic first packet of the identical greeting fixture
keeps those packets out of the Chat timings and in the interruption limit.

Unix `getrusage` user + system time across the ten batches totaled **4.539 CPU s
in 5.833 wall s** (0.778 core average, 45.4 CPU ms per visitor). This covers
setup through teardown, both loopback peers, stub LLM, synthetic HTTP TTS
and a 200 ms Chat tone. It excludes database admission, real inference and
browsers. The Milestone 2 246 µs/frame median measured the encoder alone.

**Overload policy.** Cloud-VAD audio-only sessions now write only the
continuous PCM prefix that fits the 400-packet queue. The sole producer
accounts for the partial frame, including padding on End. At overflow it
logs once, ends the queue and ignores the remaining reply and its history
entry. This can cut speech short. The accepted prefix remains interruptible
until drain. Local and manual producers still wait for space. Pipecat and
Qwen share the session callback. Qwen also retains FIFO events when its
512-event cloud inbox fills, with Close unblocking the reader. Extreme
bursts can still delay VAD through earlier events, resampling, synchronous
encoding or socket backpressure.

With no pacer running, two chunks totaling **128,001 samples** exceed eight
seconds at 16 kHz by one sample. The original loop blocked on final padding.
The regression reached speech-start, canceled exactly once and ignored stale
callbacks **10/10** times with the fix. Separate tests cover the last padded
slot and VAD delivery through a saturated Qwen inbox. Real-provider interrupt
latency remains unmeasured.

Both Go builds (default and cgo-free), vet, the full Go race suite and all
27 Node tests passed.

### Real-chain and asset gates

No configured real speech chain or provider credentials were available.
For a real run, publish a dedicated audio-only channel with the selected
brain and test against a disposable database and an empty dynamic pool.

- For local speech, supply `--tts` and a valid `--voice` for a service returning
  streamed 24 kHz mono signed 16-bit LE PCM from `POST /v1/audio/speech`.
  For voice Chat also configure `--asr` (AsrEngine gRPC), `--llm`,
  `--llm-model` and any provider authentication outside the checkout.
- For cloud VAD, supply a Qwen realtime URL, `QWEN_RT_KEY`, model, voice
  and `server_vad` or `smart_turn`, or configure a Pipecat brain and
  `brain.pipecat_url` for its protobuf WebSocket transport. For mic input
  cored still needs the ASR worker for Opus decoding and its startup gate
  requires a configured LLM or Qwen realtime URL.
- The lab receives only. Use a send/receive Opus visitor with consented
  Mandarin input to verify transcripts, responses, queued VAD barge-in and
  recovery. Include long responses to quantify truncation. Repeat the
  physical desktop capture and naturalness checks before acceptance.
- Keep Pip procedural. Humanoit import remains gated on documented model,
  texture, likeness and browser redistribution rights. Verify morph bindings
  and materials only after clearance.
