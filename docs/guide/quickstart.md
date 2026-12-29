---
title: Quickstart
---

# Quickstart

Choose what you want to see in the browser. Only the 2D visitor needs a server-side avatar worker.

| Mode | Avatar worker | PostgreSQL | First check |
|---|---|---|---|
| [2D visitor](#visitor) · `web/user` | Local or remote | Optional for direct sessions | Watch the avatar read your text |
| [Browser-only VRM preview](#preview) · `web/vrm-demo` | None | None | Watch Pip react to test sounds |
| [Live VRM channel](#live) · `web/vrm-demo` | None | Required | Hear a published `audio_only` channel speak |

Start each section at the repository root.

```bash
git clone https://github.com/honwee/mynah.git
cd mynah
```

## 2D visitor {#visitor}

The dev stack runs cored, the Smart Turn detector and EdgeTTS (CPU, outbound internet required). You supply a local or remote avatar worker. The direct visitor page uses `/offer`. **Dev Compose starts no database or admin console.** For published video channels and the console, see [Deploy](./deploy).

Use a Linux host with Bash, Git, Docker 25+, Compose v2 and OpenSSL 1.1.1+. From a fresh checkout, prepare the dev certificate **on the host** before starting cored.

```bash
cd deploy/compose
test -f .env || cp .env.example .env
bash init-dev-tls.sh
```

The script creates `tls/cored.crt` and `tls/cored.key` at the repository root. cored mounts that directory read-only. Reruns reuse a valid local pair and refuse incomplete or invalid files. For a real hostname, supply a matching certificate as described in [TLS](./deploy#tls).

Edit `.env`, keep the required paths populated and choose **one** worker option below. For a single host, set `MYNAH_WORKER_BIND=127.0.0.1` to keep inference ports private.

### Local GPU {#path-b-docker-compose-with-a-gpu}

Install the NVIDIA driver and NVIDIA Container Toolkit with CDI. For GPU 0, check that Docker lists the device.

```bash
sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml
docker run --rm --device nvidia.com/gpu=0 ubuntu:22.04 nvidia-smi -L
```

For **FlashHead**, set `FLASHHEAD_GPU=0`, `AVATAR_ADDR=127.0.0.1:9421` and a writable absolute `FLASHHEAD_DIR`. The script downloads the engine and weights. The portrait is bundled.

```bash
bash setup-flashhead.sh --compose
docker compose up -d --build cored flashhead
```

For **wav2lipLS** on a smaller GPU, use `AVATAR_GPU=0`, `AVATAR_ADDR=127.0.0.1:9420`, `FACE_SIZE=256` and an absolute `PL_MODELS_DIR`. Supply a trusted [baked avatar](https://github.com/honwee/mynah/blob/main/deploy/compose/README.md#alternative-avatar-engine-wav2lipls-opt-in-profile) or set `DEFAULT_AVATAR_URL`. Run these commands instead of the FlashHead commands. Setup starts the worker.

```bash
bash ../setup/wav2lipls.sh --compose
docker compose up -d --build cored
```

With `--compose`, nonempty shell settings override the last matching assignment in `deploy/compose/.env`. Use literal absolute paths. The installers never execute the file. Without the flag, wav2lipLS uses shell settings and checkout-local defaults. FlashHead provisioning still reads `FLASHHEAD_DIR` from `.env`.

### Remote worker {#path-c-no-gpu}

Set `AVATAR_ADDR` to a running worker's private `host:port`. Skip local GPU setup and downloads. Start cored and its dependencies only.

```bash
docker compose up -d --build cored
```

### Test the visitor

Run `docker compose logs -f cored`. Wait for `worker <address> healthy` and `cored listening`. Open [dev HTTPS](https://localhost:8455/) (self-signed) or [HTTP on loopback](http://127.0.0.1:8050/).

1. Switch off **语音对话** (microphone) and click **开始连接** (connect).
2. When the session ID appears, select **Echo 复读**, enter a sentence and click **发送** (send). Expect speech and lip-synced video. Echo needs TTS only in addition to the avatar worker.
3. For **Chat LLM**, configure `LLM_URL`, `LLM_MODEL` and optionally `LLM_KEY`. For microphone chat, also run an ASR worker at `ASR_ADDR` (default `127.0.0.1:9402`) and allow microphone access on a secure origin. Recreate cored after changing `.env`.

The optional `python3 ../setup/helper.py` wizard at `http://127.0.0.1:9500/` handles LLM, TTS and avatar setup. It does **not** provision ASR or initialize TLS. Its local TTS installer runs Qwen3-TTS, which shares the default port with EdgeTTS. See the [Compose guide](https://github.com/honwee/mynah/blob/main/deploy/compose/README.md) for details.

## Browser-only VRM preview {#preview}

Use Python 3 and a WebGL 2 browser with access to jsDelivr. No cored session, model download or server GPU is needed.

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

Open [the local lab](http://127.0.0.1:8000/) in Chrome or Edge and click **Play demo**. Pip's mouth should cycle through five vowel shapes and close between pulses. **Stop** silences playback. **Load model** lets you try your own self-contained VRM file. Local microphone input drives the meter and mouth in the browser.

## Live VRM channel {#live}

Use the same browser with Go 1.26, a running [TTS service](./tts) and a dedicated PostgreSQL database with pgvector. Set `DATABASE_URL` to its DSN. Use a separate database from any active cored instance because startup clears channel session records.

If you need a speech service, you can start EdgeTTS alone on a Linux host with Docker Compose v2 and outbound internet.

```bash
(cd deploy/compose && MYNAH_WORKER_BIND=127.0.0.1 docker compose --env-file .env.example up -d --build tts-edge)
```

Start cored with an unused dynamic pool range. This allows an empty pool at startup. A fixed `--worker` would wait for an avatar worker. The example assumes EdgeTTS on port 8091.

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --tts http://127.0.0.1:8091 --voice en-US-AriaNeural \
  --stun= --ice-tcp 127.0.0.1:8444
```

In a second terminal, use the [admin API](/api/admin-api) on `127.0.0.1:9080`.

1. Sign in as `admin` via `POST /api/v1/auth/login`. On first boot, use the initial password printed once in cored's log. Set `ADMIN_TOKEN` to the returned `data.token`.
2. Change the initial password via `POST /api/v1/auth/password` using that bearer token. By default, the token stays valid. If [admin token revocation](#admin-tokens) is enabled and the response includes `data.reauth_required: true`, sign in again with the new password and replace `ADMIN_TOKEN` with the new `data.token`.
3. Publish a public test channel on loopback.

```bash
curl -fsS http://127.0.0.1:9080/api/v1/channels \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Avatar lab","slug":"avatar-lab","audio_only":true,"max_concurrent":1,"greeting":"Welcome"}'
```

Open [the live lab](http://127.0.0.1:8020/?slug=avatar-lab) and click **Connect**. Expect a greeting, one incoming WebRTC audio track and browser-rendered mouth motion. **Speak** reads typed text via TTS. **Interrupt** stops it. This page sends no microphone or video and needs no LLM or ASR for this test.

`audio_only` is set at channel creation. Ordinary video channels and raw `/offer` still need an avatar worker. Use `/?slug=…` for the lab. If a channel requires a visitor token, append `&k=VISITOR_TOKEN`. Keep admin credentials out of visitor URLs.

See [Deploy](./deploy) for production TLS, worker access, session tokens and MuseTalk bake directories.

### Optional admin token revocation {#admin-tokens}

To revoke admin JWTs on password changes, add `--revoke-admin-tokens-on-password-change` to the cored command above (default `false`). Use the same startup setting on every replica serving the admin API. Admin JWTs expire after 24 hours.

**Enabling revocation forces anyone with a token that lacks `ver` to sign in again. Disabling it during rollback can make revoked tokens valid again until their original expiry.**

| Admin token or event | Off (default) | On |
|---|---|---|
| Pre-upgrade JWT without `ver` | Valid until expiry | Rejected immediately |
| JWT issued while off | Valid until expiry | Rejected immediately |
| `ver` matches the account's current version | Valid until expiry | Valid until expiry |
| Stale `ver` | Valid until expiry | Rejected |
| Password change succeeds | Existing logins stay valid | All earlier tokens for that account are revoked, including the caller's |
| Password change fails | No revocation | No revocation |
| cored restarts | Tokens keep their original expiry | Revocations persist in PostgreSQL |
| Verification database unavailable | No database lookup | Access denied (HTTP 503) |

Only JWTs issued with revocation enabled carry the account's version in `ver`. Every successful password change advances that version, even while revocation is off. Revocation applies at the next authorization check after the change commits. Requests already admitted and active streams continue.
