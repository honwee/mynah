# Mynah demo with a Colab FlashHead worker

**Decision · 2027-01-01.** Run the web app, signaling and relay on a single
Antigravity Starter Tier Cloud Run instance in `asia-east1`. An operator
starts a Colab T4 worker for one live video session. The demo must still be
usable while the GPU is starting or unavailable.

**Prototype scope.** [deploy/colab-relay](../../deploy/colab-relay/) contains
a standalone transport test and a separate GPU benchmark. Publishing the two
server files gives an operator a browser console, presence updates and a
synthetic image round trip. The benchmark exercises the engine in Colab.
Neither connects the full conversation stack. The console displays a
fallback notice. Live speech, VRM rendering, the cored bridge and real
FlashHead frames over the relay are integration work.

## Full demo architecture

```text
Browser                        Cloud Run, min 0 / max 1
page                 <--HTTPS--> frontend + session signaling
mic, playback, VRM   <---WSS---> media relay + Mynah backend
                                   |--- transcript + context --> Adaption
                                   |--- reply text -----------> TTS
                                   |
                                   | WSS initiated by Colab
                                   | reply PCM down, video up
                                 Colab T4 · FlashHead
                                 optional SenseVoice
```

The [current cored path](../guide/architecture.md) negotiates WebRTC and
dials a bidirectional `AvatarEngine.Session` gRPC stream to an addressable
worker. Starter Tier accepts HTTP(S) on one port. Signaling fits, but it
cannot terminate the UDP media path. Colab accepts no inbound connections,
so cored cannot dial the GPU either. Both clients initiate WebSockets to
the HTTPS origin. The platform terminates TLS and forwards the HTTP upgrade
on `PORT`. No inbound Colab port, tunnel or public gRPC server is needed.

For a full turn, add these pieces behind the same origin.

1. Adapt browser controls and microphone audio to the session layer over WSS.
   Keep admission, turn state, interruption and reply pacing in the backend.
   Send the mic to SenseVoice. Only the transcript and required conversation
   context go to Adaption. Select provider `adaption`, keep the configured
   `api_key` empty (it takes precedence) and supply `ADAPTION_API_KEY` only
   through the backend environment. Use the provider defaults.
2. Stream reply text to a configured TTS service. Keep a copy of reply PCM
   at the backend for independent playback and fallback. The avatar receives
   **reply speech**, never raw microphone audio. A relay adapter should map
   the [avatar contract](../../proto/avatarengine/v1/avatarengine.proto) to
   the connected worker, preserving start, audio order, interrupt and close.
   Keep the existing gRPC path for addressable workers.
3. Pace video against the browser's reply audio clock. Add timestamps, turn
   generations for barge-in, codec negotiation and a bounded playout buffer
   before using this for live media. WebSockets deliver in order over TCP,
   so a late frame can delay newer audio and video. The PNG smoke test does
   not establish usable video bandwidth or end-to-end latency.

### SenseVoice placement

| Option | Benefit | Constraint |
| --- | --- | --- |
| Colab alongside FlashHead | Uses a GPU where SenseVoice has already run individually. | Add a distinct mic stream and transcript/VAD responses on the outbound link. Measure contention and joint VRAM before enabling both. Losing Colab also loses voice input. |
| CPU in the cloud backend | Keeps voice input available during an avatar outage. | Test `workers/asr/server.py --device cpu` in a resource budget that fits Starter Tier, including load time and memory. No separate public port. Feasibility remains unverified. |

Start with isolated FlashHead measurements. If cloud CPU cannot sustain
SenseVoice, try the shared T4 and retain text entry during Colab outages.
The ASR worker's decode-only mode skips transcription. Neither ASR placement
is part of the two-file relay.

## Prototype protocol

Run a **single process** with concurrent requests and in-memory assignments.
One socket can register as the worker. Multiple browser sockets can watch
presence, and one at a time can drive the engine. The engine carries motion
state across audio chunks, so interleaving callers would mix sessions.

| Endpoint | Purpose |
| --- | --- |
| `GET /` | Serve `index.html` from beside `relay_server.py`. |
| `GET /health` | Return `{"ok":true}` for a live relay, even when Colab is down. |
| `GET /status` | Public `{"worker_online":false}` or `{"worker_online":true}`. Presence alone says nothing about GPU speed or availability for a second caller. |
| `/worker`, `/browser` | WebSocket upgrade. Authenticate in the first text message within 5 seconds. |

The relay and worker read `RELAY_TOKEN` from the environment. The operator
enters it in the trusted console's password field. Both roles send a JSON
object with `type` set to `auth` and the value in `token`. The worker also
sets `engine` to `flashhead`. Invalid credentials and attempts to replace a
connected worker close with code 1008. Authenticate over WSS except on
loopback. A single shared secret authorizes **both roles**. Keep this
console operator-only.
For visitor access, issue short-lived, session-scoped browser credentials
separate from the worker secret.

After authentication, text messages use JSON with a `type` field.

1. The worker receives `registered` and sends `{"type":"heartbeat"}` every
   10 seconds. The relay echoes that message. Each end uses a 30-second
   heartbeat deadline. Browsers receive `status` with `worker_online` on
   admission and changes.
2. The first browser to send `{"type":"test","message":"hello"}` or binary
   audio gets the assignment. The relay sends `{"type":"start","session":1}`
   before the payload. The relay returns `{"type":"error","message":"busy"}`
   to competing callers or `offline` if no worker is registered.
   The relay adds its session number to JSON sent to the worker and
   strips it from `result` or `error` replies to the browser. All three
   control types carry a `message` string of at most 4,096 characters.
3. Each browser binary message carries 16 kHz mono float32 little-endian
   PCM. Each binary reply contains one PNG. On the worker link only, prefix
   both directions with a **four-byte unsigned big-endian session number**.
   This lets the relay discard frames or replies for a previous owner.
   Mock output exercises routing without a model.
4. A browser `stop` or disconnect releases the assignment. The worker gets
   `stop` with the session number. A new assignment starts a fresh session.
   No audio or frames are replayed.

**Backpressure.** Limit WebSocket messages to 1 MiB, including any worker
prefix. Close slow peers if a write cannot drain in 3 seconds. For live
inference keep heartbeat handling off the GPU path. Bound audio **before**
`FlashHeadEngine.push_audio` because the engine's input queue is unbounded.
Pause the producer at the high-water mark, discard obsolete video before
sending and interrupt a turn that falls too far behind. Prefer audio-only
playback over continually growing delay.

For real frames, replace the mock loop in `worker_client.py` with a consumer
of [FlashHeadEngine](../../workers/avatar/flashhead_engine.py). Instantiate
the model, call `load_avatar` and `warmup` once, then use `start_session`
on assignment. Convert each audio payload to float32 samples, call
`push_audio`, and drain `read_video_frame` on a separate thread. Encode
the returned image, tag it with the current assignment and reject stale
generations after `interrupt`. Call `close_session` on stop or socket loss.
Keep model imports inside the GPU environment.

## Startup, fallback and recovery

- **Cold start.** Let the visitor begin on browser VRM. Display “Video
  unavailable” until a worker is ready. Only an operator can start Colab,
  and allocation, installation, model download, load and warmup can take
  minutes. Show progress in the notebook. A real worker should register
  only after warmup. Offer video at the next turn boundary.
- **No GPU, busy GPU or mid-turn loss.** On disconnect or heartbeat expiry,
  clear the assignment, broadcast offline on worker loss and discard queued
  video. In the full demo, finish the current reply from backend audio,
  animate Pip from that audio and keep conversation state in the backend.
  Use text input if ASR was on Colab. Reuse the [VRM lab and
  `audio_only` path](./vrm-browser-avatar-prototype.md) for worker-free
  replies. The existing live lab still uses WebRTC. It needs a WebSocket
  audio input, and channel mode is fixed at creation. Use a preconfigured
  audio-only channel or equivalent session branch.
- **Socket loss.** Cloud Run requests time out after 5 minutes by default,
  up to 60 minutes if configured. Heartbeats detect loss and cannot extend
  that deadline. A running worker registers again after a one-second delay,
  doubling the delay on repeated failures up to 30 seconds. A reclaimed
  runtime needs a human restart. A connected console
  can send a fresh test when presence returns. If the browser socket also
  closed, reconnect and authenticate again. A new relay process starts
  empty, so a full demo must treat lost backend state as a new conversation.
- **Idle.** Close sockets and release the Colab runtime after the demo.
  A live WebSocket is an active request and can keep the app from scaling
  to zero. All sockets must reach the same process. This design offers no
  durable session store, multi-instance routing or uptime guarantee.

## GPU budget and benchmark

AI Pro provides 200 compute units per month. At approximately 1.30 CU per
T4 hour, `200 / 1.30 ≈ 154` allocated hours per month, or about 5.1 hours
per day over 30 days, is the theoretical ceiling at that rate. A 30-minute
allocation costs about 0.65 CU. Include setup, idle time and retries.
Interactive start only, no background execution. Sessions may be reclaimed
and a T4 is subject to availability.

FlashHead's roughly 6.6 GB footprint and the 12 GB one-session recommendation
make a 16 GB T4 worth testing. The 4090 reference of roughly 0.86–1.15 s to
initial lip-synced output and 1.56× realtime is hardware- and workload-specific.
**T4 performance is unmeasured.**

Upload [flashhead-t4-benchmark.ipynb](../../deploy/colab-relay/flashhead-t4-benchmark.ipynb)
via **File → Upload notebook** in Colab. Select a fresh T4 under **Runtime →
Change runtime type**, connect and use **Runtime → Run all**. Stay connected.
Record the GPU model and memory, dependency and model setup times, warmup,
first CPU frame after a full synthetic chunk, sustained FPS, throughput
relative to target FPS and peak CUDA memory. A speed above 1× means the
engine outpaces the supplied audio. This excludes microphone capture, chunk
fill, ASR, Adaption, TTS, encoding and network delays. Record a failed stage
separately if setup, GPU compatibility or inference fails.

## Operator handoff

### Local check

From the repository root with Python 3.10+ run
`python3 -B -m unittest discover -s deploy/colab-relay -v`.
In two Bash terminals, run `read -rs RELAY_TOKEN && export RELAY_TOKEN`
and enter the same private, random value at each hidden prompt. Start the
relay in the first terminal and then the worker in the second.

```sh
python3 deploy/colab-relay/relay_server.py
```

```sh
python3 deploy/colab-relay/worker_client.py --relay ws://127.0.0.1:8080 --mock
```

Open `http://127.0.0.1:8080/`, authenticate and click **Send test** to check
for a reply and image. Click **Send tone** to test synthetic PCM. Stop the
worker and confirm the offline notice. The relay binds all interfaces,
so keep this check on a trusted development host.

### Publish a new Starter Tier app

1. In Antigravity / AI Studio, create a **new** app. Supply only
   `relay_server.py` and `index.html` and paste the
   [deployment prompt](../../deploy/colab-relay/antigravity-deploy-prompt.md).
   Direct `gcloud` deployment was rejected for this account.
2. Open **Publish**. Choose free Starter Tier, `asia-east1`, a new subdomain
   (`mynah-demo` or `mynah-live`), scale 0–1 and concurrent HTTP requests.
   Check `/health` and select 60 minutes if the timeout is configurable.
   Leave `honwee.cloud.run` and `lumist-beam.cloud.run` untouched. The new
   app uses a third slot out of ten. Stop if billing is required.
3. Set `RELAY_TOKEN` and `ADAPTION_API_KEY` privately in the runtime
   environment. The relay reads only the former. Review the new target
   and click **Publish**. Copy its HTTPS origin, verify `/health` returns
   200 and `/status` reports offline, then open the console.

### Check real Colab dial-out separately

Use a fresh interactive CPU notebook for this mock test. In the **Files**
pane, upload `worker_client.py` and `relay_server.py` together to `/content`.
Run this foreground cell and enter the published HTTPS origin without a path
and the shared secret at the prompts.

```python
import getpass
import subprocess
import sys

origin = input("Published HTTPS origin: ").strip().rstrip("/")
if not origin.startswith("https://"):
    raise ValueError("Use the published HTTPS origin")
subprocess.run(
    [sys.executable, "/content/worker_client.py", "--mock",
     "--relay", "wss://" + origin.removeprefix("https://")],
    env={"RELAY_TOKEN": getpass.getpass("Relay secret: ")},
    check=True,
)
```

When the worker prints `FlashHead mock registered`, authenticate in the
browser, check online status and click **Send test** and **Send tone**.
Verify the reply and frames, interrupt the cell and confirm offline status.
Repeat to check a fresh assignment. Disconnect and delete the runtime.
This tests Colab egress independently of FlashHead.

## Privacy and asset boundaries

Use synthetic audio and a license-cleared repository demo avatar only
(`workers/avatar/assets/luna.cond.png` for the benchmark, Pip for VRM).
Download only the public weights used by the repository setup into the
ephemeral runtime. Review [model terms](../../LICENSING.md) before any wider
distribution. Never upload private checkpoints, portraits or recordings.
Keep secrets out of URLs, source, saved notebook cells, outputs, logs and
browser storage. Do not log media or conversation content. Keep the
Adaption key out of Colab and the browser. Rotate the shared relay secret
if exposed.
