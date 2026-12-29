# Mynah — development with Docker Compose

| Mode | Requirements | Expected result |
|---|---|---|
| 2D visitor (`web/user`) | cored, TTS and a local or remote avatar worker. Direct sessions can run without a DB. | WebRTC audio and lip-synced video |
| Browser-only VRM preview (`web/vrm-demo`) | Static HTTP server, WebGL 2 and access to jsDelivr. No cored, worker or DB. | Pip animates to local audio |
| Live VRM (`web/vrm-demo`) | cored, TTS, PostgreSQL with pgvector and a published `audio_only` channel. No avatar worker. | Browser renders the avatar from incoming WebRTC audio |

Both Compose files serve the 2D visitor. For the VRM lab, start at the repository root. For detailed instructions in [English](../../docs/guide/quickstart.md) or [简体中文](../../docs/zh/guide/quickstart.md), see the quickstart.

```bash
# Browser-only preview. Open http://127.0.0.1:8000/ and click Play demo.
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

For live VRM, use Go 1.26, a dedicated database DSN in `DATABASE_URL` and a matching TTS service and voice. An unused `--worker-pool` range lets cored start without a worker.

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --tts http://127.0.0.1:8091 --voice en-US-AriaNeural --stun= --ice-tcp 127.0.0.1:8444
```

[Publish the lab channel](../../web/vrm-demo/README.md#live-replies) via the admin API on `127.0.0.1:9080`. Open [the live lab](http://127.0.0.1:8020/?slug=avatar-lab), click **Connect** and try **Speak**. The page receives audio only and sends no microphone or video.

## Dev Compose prerequisites for 2D

`docker-compose.yml` starts cored, FlashHead, Smart Turn and EdgeTTS. It uses host networking. Pick free ports, and allow outbound internet for EdgeTTS. **No DB or admin console is configured.** Supply your own LLM for chat and an ASR worker for voice input.

- Linux, Bash, Git and OpenSSL 1.1.1+ on the host.
- Docker 25+ with Compose v2.
- For a local avatar worker, an NVIDIA driver and NVIDIA Container Toolkit with CDI. Check the GPU you intend to use.

  ```bash
  sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml
  docker run --rm --device nvidia.com/gpu=0 ubuntu:22.04 nvidia-smi -L
  ```

## Configure and initialize dev TLS

Start at the repository root. Run the remaining Compose commands from `deploy/compose`.

```bash
cd deploy/compose
test -f .env || cp .env.example .env
"${EDITOR:-vi}" .env
bash init-dev-tls.sh
```

- Keep required paths populated, even for inactive profiles. Compose interpolates the whole file. Replace the sample `/srv` paths with absolute paths on your host. Set `FLASHHEAD_GPU` or `AVATAR_GPU` to your CDI index. The example uses `2`. A single card is usually `0`.
- For local HTTPS, the host command creates `tls/cored.crt` and `tls/cored.key` (mode `0600`) in the repository root. The self-signed certificate covers `localhost`, `127.0.0.1` and `::1` for 365 days. The container mounts `tls/` read-only. A valid local pair is reused. If one file is missing, invalid or mismatched, restore a matching pair or move the files aside before retrying. Fix excessive key permissions with `chmod 600 ../../tls/cored.key`.
- For a real hostname, supply trusted files in `tls/` and set `CORED_TLS_CERT` and `CORED_TLS_KEY` relative to `/app`. The initializer only handles the dev filenames. Production uses separate paths.

### How the installers resolve model paths

`--compose` reads single-line assignments from `deploy/compose/.env` as data. A nonempty shell value wins, then the last assignment in the file. Blank optional values use script defaults. Quote paths containing spaces or `#`. Write literal absolute paths without `~`, substitutions or variable references. The installers never source `.env`.

| Command in `deploy/compose` | Behavior with `--compose` |
|---|---|
| `bash setup-flashhead.sh --compose` | Fetch the engine and weights into `FLASHHEAD_DIR`. |
| `bash ../setup/avatar.sh --compose` | Resolve `FLASHHEAD_DIR` before provisioning and start `flashhead` with the same mount. |
| `bash ../setup/wav2lipls.sh --compose` | Fetch the checkpoint, bake and HuBERT under `PL_MODELS_DIR` and start `avatar` with those paths. |

The selected root must be an absolute model directory. Avoid the filesystem root, `..` segments and colons. The installers also read the worker's GPU and port, `HF_ENDPOINT` and, for wav2lipLS, the asset paths, download URLs and `FACE_SIZE`. To use Hugging Face directly set `HF_ENDPOINT=https://huggingface.co`.

The launchers export the resolved paths to their own Compose process. A later, separate `docker compose` command still needs the same settings in your shell or `.env`.

Without the flag, wav2lipLS uses shell settings and defaults to `<checkout>/.data/models`. FlashHead provisioning still checks the shell and `.env` for `FLASHHEAD_DIR` before falling back to `<checkout>/.data/SoulX-FlashHead`. The unflagged launchers retain their existing shell defaults.

## Run

For the default **FlashHead** worker, set `FLASHHEAD_DIR` to a writable absolute path and `AVATAR_ADDR=127.0.0.1:9421`. Setup clones SoulX-FlashHead and fetches its weights. It uses the bundled portrait `workers/avatar/assets/mynah-default.jpg`. Optional settings are `FLASHHEAD_AVATAR` and `FLASHHEAD_IDLE_DIR`.

```bash
bash setup-flashhead.sh --compose
docker compose up -d --build cored flashhead
docker compose ps
docker compose logs -f cored
```

For a **remote worker**, set `AVATAR_ADDR` to its private `host:port`. Skip local model downloads and start `docker compose up -d --build cored`. Compose also starts `turn` and `tts-edge`. For the lighter local worker, use the [wav2lipLS instructions](#alternative-avatar-engine-wav2lipls-opt-in-profile) instead.

Wait for `worker <address> healthy` and `cored listening`. Open [dev HTTPS](https://localhost:8455/) (self-signed) or [loopback HTTP](http://127.0.0.1:8050/). Disable **语音对话**, click **开始连接**, choose **Echo 复读** and send text. Expect speech and lip-synced video.

For chat, set `LLM_URL`, `LLM_MODEL` and optionally `LLM_KEY`. For microphone input, also set `ASR_ADDR` and use a secure origin. The bundled Smart Turn detector judges the end of an utterance. A separate ASR worker handles transcription. With the Python dependencies and SenseVoiceSmall and FSMN-VAD models already installed, `bash ../../workers/asr/run_asr_worker.sh 0 9402` starts that worker on GPU 0.

### Optional setup wizard

`python3 ../setup/helper.py` opens a setup service at `http://127.0.0.1:9500/` for LLM, TTS and avatar provisioning or connection. It writes a managed block in `.env` and runs the launchers without `--compose`. It does not install ASR, initialize TLS or configure a database. Local TTS installation runs Qwen3-TTS. Avoid a port conflict with EdgeTTS on `8091`. **Launch** runs `docker compose up -d cored` with its dependencies, so the avatar worker must already be provisioned.

## Alternative avatar engine: wav2lipLS (opt-in profile)

cored dials **one** avatar worker. The default `up` runs **FlashHead** (`flashhead`,
:9421). A lighter engine is available behind a compose **profile** — not started
unless you ask for it:

| Engine | Profile | Port | Image | Notes |
|---|---|---|---|---|
| **FlashHead** (512 float head) | *(default)* | 9421 | `mynah/flashhead:dev` | best quality; heavier (diffusers/xfuser/mediapipe); needs `setup-flashhead.sh` |
| **wav2lipLS** | `wav2lipls` | 9420 | `mynah/avatar:dev` | Low VRAM. `FACE_SIZE=256` selects the public release. For `384`, request weights from the community group or mynah@au56.com. |

Keep **`FACE_SIZE=256`** for [wav2lipls-256.pth](https://github.com/honwee/mynah/releases/download/v0.1.0/wav2lipls-256.pth).
Setup downloads it to `$PL_MODELS_DIR/wav2lipls/wav2lipls-256.pth` if absent.
The worker checks the weights and logs an override to **192px** for this file.
Native 256 and 384 checkpoints keep their own resolutions.

Supply a baked avatar under `$PL_MODELS_DIR/avatars/personalive-default/`
(`full_imgs/`, `face_imgs/`, `coords.pkl`) or set `DEFAULT_AVATAR_URL` for setup.
Use square 192px face crops for the public file. The worker also accepts uniform
256px crops and logs when it downsizes them in memory. Full frames stay unchanged.

Set `AVATAR_ADDR=127.0.0.1:9420` in `.env`, choose `AVATAR_GPU`, and set `PL_MODELS_DIR`. If overriding `WAV2LIPLS_CKPT`, `AVATAR_DIR` or `WAV2LIPLS_HUBERT_DIR`, use absolute paths beneath that root. The worker mounts it read-only at the same path. You can set `WAV2LIPLS_CKPT_URL` and `DEFAULT_AVATAR_URL` in `.env` for this setup mode. Use only trusted downloads.

```bash
bash ../setup/wav2lipls.sh --compose
docker compose up -d --build cored
docker compose --profile wav2lipls logs -f avatar cored
```

Setup downloads missing assets and runs `docker compose --profile wav2lipls up -d --build avatar`. Naming `cored` in the next command avoids starting FlashHead.

### FlashHead cold start (torch.compile)

FlashHead's cold start is dominated by `torch.compile`, not model load. Measured
on a 4090 (lite model, 4 sample steps, `chunk_dur` ≈ 0.96s):

| `COMPILE_MODEL`/`VAE` | cold start | steady-state rtf | |
|---|---|---|---|
| `1`/`1` (compile on) | ~139s warm cache / ~300s cold cache | **2.28×** | max headroom; matches prod `:9412` |
| `1`/`0` (VAE off) | ~115s | 2.24× | barely helps — VAE compile is a tiny share |
| **`0`/`0` (compile off — default)** | **~14s** | **1.56×** | 10× faster cold start, still comfortably realtime |

Model load alone is ~15s; the rest is Dynamo trace + inductor codegen + autotune.
The inductor **kernel** cache (persisted on the `avatar-cache` volume) does *not*
cover the trace/guards, so even a warm cache stays ~124s with compile on.

The compose default is **compile OFF** (`FLASHHEAD_COMPILE_MODEL=0` /
`FLASHHEAD_COMPILE_VAE=0`): a 14s cold start at 1.56× realtime beats a 139s one at
2.28× for a dev/demo stack. `setup-flashhead.sh` applies the compile toggles to the bind-mounted repo automatically.

Set both to `1` in `.env` to restore max throughput headroom (e.g. if you need the
2.28× margin for heavy interrupt/jitter). The `avatartrain` worker defaults compile
**off** too — baking renders one neutral frame offline and never needs the compiled
steady state, which cuts each bake's Stage A by ~265s.

### Avatar-training worker (profile `avatartrain`)

The dev profile starts a standalone worker on `:9425`. Dev cored omits
`--db`, so its admin upload routes are disabled. The worker image builds on
`mynah/flashhead:dev` and runs `/train` in a dedicated MediaPipe environment.
`/extract` and `/bake` share the LivePortrait and FlashHead runtime.

```bash
docker compose --profile avatartrain up -d --build avatartrain
```

| Endpoint | Method | Contract | Cost |
|---|---|---|---|
| `/train` | POST `{job_id,name,video_path}` | Extract `portrait.jpg` and `meta.json` (poll `/train/status/{job_id}` with the returned ID) | CPU, ffmpeg + MediaPipe |
| `/extract` | POST | LivePortrait motion template → `.pkl` in `MOTION_PKL_DIR` | GPU, ~1–2 min |
| `/bake` | POST | FlashHead neutral → LivePortrait transfer → ffmpeg → `idle_<name>.h264f` | GPU, ~6 min |

For tests, set `PL_TRAIN_MODE=simulate` in the worker environment to simulate
`/train` progress without processing video.

Repos (`LIVEPORTRAIT_DIR`/`FLASHHEAD_DIR`) + model weights are
bind-mounted read-only; output dirs (`TRAIN_ARTIFACT_DIR`/`MOTION_PKL_DIR`/`BAKE_DIR`/
`BAKE_CACHE_DIR`) read-write. Idle baking also needs an external `render_neutral.py`
(`RENDER_NEUTRAL`, not shipped here) and, for half-body mode, face-parse weights
(`FACEPARSE_DIR`). Check [licensing](../../LICENSING.md) for the components you use.

## Dev loop

| You changed… | Do this |
|---|---|
| Go (`cmd/`, `internal/`, `app/`) | `docker compose up -d --build cored` |
| FlashHead worker code | `docker compose restart flashhead` (code is bind-mounted) |
| Python deps (`requirements-*.txt`) | `docker compose up -d --build flashhead` |
| Ports / model paths / voice (`.env`) | `docker compose up -d cored flashhead` |

For wav2lipLS use `--profile wav2lipls` and substitute `avatar` for `flashhead`. For example, run `docker compose --profile wav2lipls logs -f avatar`.

## Services & ports (defaults)

| Service | Port | GPU | Talks to |
|---|---|---|---|
| `cored` | 8050 http / 8455 tls | — | avatar worker, turn, EdgeTTS, external LLM/ASR |
| `flashhead` (default) | 9421 | CDI `FLASHHEAD_GPU` | — |
| `tts-edge` | 8091 | CPU | Microsoft Edge online voices |
| `avatar` (wav2lipLS) | 9420 | CDI `AVATAR_GPU` (→ `cuda:0` in-container) | — |
| `turn` (detector) | 9416 | CPU | — |

The dev defaults point to external Ollama at `127.0.0.1:11434` and ASR at `127.0.0.1:9402`. The turn detector does not provide ASR.

## Production stack (`docker-compose.full.yml`)

Read the [deployment guide](../../docs/guide/deploy.md) before starting. Copy `.env.prod.example` to `.env.prod`, replace the example paths and configure the required credentials, including `POSTGRES_PASSWORD` and `QWEN_RT_KEY`. Supply real TLS files. The production defaults are `tls/server.fullchain.crt` and `tls/server.key`.

With PostgreSQL and pgvector already running on the host, start one MuseTalk worker and its supporting services. Full Compose builds the local DSN from `POSTGRES_*`. Changing `PL_DB_DSN` alone has no effect. The optional `db` profile can start a dedicated PostgreSQL instance.

```bash
docker compose --env-file .env.prod -f docker-compose.full.yml up -d --build cored musetalk asr tts-edge
docker compose --env-file .env.prod -f docker-compose.full.yml logs cored
```

| Service | Port | GPU | Notes |
|---|---|---|---|
| `cored` | 8020 HTTP / 8443 visitor HTTPS / 9443 admin HTTPS | — | Dynamic worker pool |
| `musetalk` | 9414 | `MUSETALK_GPU` (1) | One session per worker |
| `musetalk2` | 9417 | `MUSETALK_GPU` (1) | Second worker, omitted from the command above |
| `asr` | 9402 gRPC / 9404 HTTP | `ASR_GPU` (1) | SenseVoice + FSMN-VAD |
| `tts-edge` | 8091 | CPU | Default speech provider |
| `tts` | 8091 | `TTS_GPU` (0) | Optional Qwen3-TTS |

On a fresh database the initial admin password appears once in the log. Change it immediately and protect the admin listener and logs.

- cored discovers workers through `--worker-pool`. Each video session needs a free worker. Audio-only channels do not reserve worker slots.
- For training, motion extraction and idle baking, also start `avatartrain` (`IDLEBAKE_PORT`, default `9405`). cored writes training and motion videos to the persistent `avatar-uploads` volume under `/app/uploads`. The worker mounts it read-only at the same path.
- MuseTalk needs the engine repo, weights and baked avatar available at the same absolute paths on the host and inside the worker.
- Full Compose mounts `MODELSCOPE_CACHE` at `/root/.cache/modelscope`. Pre-provision SenseVoiceSmall and FSMN-VAD under `hub/models/iic/` or `models/iic/`. With cloud VAD, the microphone path still needs the ASR worker for Opus decoding. `ASR_EXTRA_ARGS=--decode-only` skips the models and disables transcription.
- EdgeTTS runs on `8091`. Stop it or change ports before starting the optional `qwen-tts` service `tts`.

## Optional hardening

These controls are opt-in. Recreate the affected services after changes. See [SECURITY.md](../../SECURITY.md) for the full scope and limitations.

- Set `MYNAH_WORKER_BIND=127.0.0.1` in `.env` or `.env.prod` on one host. Unset or empty keeps inference gRPC listeners on `[::]` and EdgeTTS on `0.0.0.0`. For remote workers, use a private IP and a firewall. cored's listeners and dial addresses are unchanged.
- Add `- --require-session-token` to the existing `cored.command` list after updating clients. It defaults to off. Return the offer's `session_token` with `sessionid` on visitor controls, including live VRM. Keep it in memory and out of logs and URLs. Channel admission tokens serve a separate purpose.
- Set `MYNAH_MUSETALK_BAKE_ROOT` in `.env.prod` to an existing trusted absolute directory, usually `AVATAR_BAKES_DIR`. All MuseTalk avatars, including the startup avatar, must be below it. Use the same root for cored, workers and bake jobs. Keep scratch separate. Empty or unset retains unrestricted paths.

## Notes

- **Host networking** is used because cored does pion WebRTC (ICE needs UDP
  ranges) and all worker/service addresses are `127.0.0.1`. There is no compose
  port isolation as a result — the ports above are bound directly on the host.
- The `tls/` certs and `web/`, `assets/` dirs are bind-mounted into `cored`;
  they are intentionally kept out of the image (`*.Dockerfile.dockerignore`).
- **License — the bundled avatar engines are usable commercially.** See the
  repo-root `LICENSING.md` for the full per-component table.
  - **FlashHead** (default engine): Apache-2.0 model + code
    ([SoulX-FlashHead](https://github.com/Soul-AILab/SoulX-FlashHead), on
    Apache-2.0 Wan 2.1). Footnotes: the *lite* model uses the LTX-Video VAE
    (verify Lightricks' LTX terms if you ship lite); the VividHead training
    *dataset* is CC-BY-4.0, which binds the dataset, not the released weights.
  - **wav2lipLS** (`wav2lipls` profile): an MIT-family architecture driving HuBERT
    audio features (`hubert-large-ls960-ft`, Apache-2.0); the downloaded weights
    are self-trained, so commercial use is the operator's to grant (subject only
    to your own training-data license). It is **not** the research-only Rudrabha
    Wav2Lip — that non-commercial engine has been removed from this repo.
  - cored and LivePortrait-based idle baking are permissively
    licensed (LivePortrait MIT; bypass InsightFace's non-commercial crop with
    `flag_do_crop=False` / MediaPipe). The turn-detector is **Smart Turn v3.2**
    (Pipecat, **BSD-2** — model + code, bundled in-repo; see repo-root `LICENSING.md`).
