---
title: Deploy with Docker Compose
---

# Deploy with Docker Compose

## Choose a runtime

| Page | What to run | Expected result |
|---|---|---|
| 2D video (`web/user`) | cored, a **local or remote avatar worker** and TTS. PostgreSQL is optional for direct `/offer` sessions. | The browser receives synchronized video and audio. |
| Browser-only VRM preview (`web/vrm-demo`) | A static file server and a WebGL 2 browser. No cored, worker or database. | **Play demo** animates Pip's mouth locally. |
| Live VRM (`web/vrm-demo`) | cored, PostgreSQL with pgvector, TTS and a published `audio_only` channel. No avatar worker. | **Connect** and **Speak** play one WebRTC audio track. The browser renders the avatar and sends no microphone or video. |

Both `deploy/compose/docker-compose.yml` (development) and `deploy/compose/docker-compose.full.yml` (production) serve `web/user`. See the [Quickstart](./quickstart) for prerequisites, publishing a live channel and testing each mode.

## Development Compose for 2D video

Run from the repository root on a Linux host with Git, Docker Compose v2, Bash and OpenSSL 1.1.1+. A local avatar worker also needs an NVIDIA GPU with CDI configured. Both stacks use host networking, so choose free ports.

```bash
cd deploy/compose
test -f .env || cp .env.example .env
# Edit .env before proceeding.
bash init-dev-tls.sh
```

The host script creates the repository's `tls/cored.crt` and `tls/cored.key` for loopback testing at `localhost` or `127.0.0.1`. It reuses a valid pair and stops without overwriting incomplete or invalid files. Both stacks mount `tls/` read-only. See [TLS](#tls) for other hosts.

Choose **one** of the following in `deploy/compose`. The `--compose` installers read model settings from `.env` as literal values. Use absolute paths and check for exported shell variables that take precedence. Keep other required paths populated for Compose interpolation.

- **FlashHead** (default). Set `FLASHHEAD_DIR` to a writable absolute path, `FLASHHEAD_GPU` to your CDI index (often `0`) and `AVATAR_ADDR=127.0.0.1:9421`. Setup fetches the engine and weights. The portrait is bundled.

  ```bash
  bash setup-flashhead.sh --compose
  docker compose up -d --build cored flashhead
  ```

- **wav2lipLS**. Set `AVATAR_GPU`, `PL_MODELS_DIR` and `AVATAR_ADDR=127.0.0.1:9420`. Supply a trusted bake in `$PL_MODELS_DIR/avatars/personalive-default/` or set `DEFAULT_AVATAR_URL`. Setup starts the `avatar` service under the `wav2lipls` profile.

  ```bash
  bash ../setup/wav2lipls.sh --compose
  docker compose up -d --build cored
  ```

- **Remote avatar worker**. Set `AVATAR_ADDR` to the reachable private `host:port` of an already running worker. Skip local model provisioning. Start only cored and its dependencies.

  ```bash
  docker compose up -d --build cored
  ```

In each case cored brings up `turn` (turn detection) and `tts-edge` (CPU, outbound internet required). Dev Compose provisions **no ASR, LLM, database or admin console**. For chat, supply `LLM_URL`, `LLM_MODEL` and optionally `LLM_KEY`. Voice input also needs a reachable ASR worker at `ASR_ADDR`. The turn detector alone cannot transcribe speech.

```bash
docker compose ps
docker compose logs -f cored
```

Wait for `worker <address> healthy` and `cored listening`. Repeated retries mean the worker is still warming up or unreachable. On the host open [HTTP on loopback](http://127.0.0.1:8050/) or [dev HTTPS](https://localhost:8455/) (self-signed). Turn off **语音对话**, click **开始连接**, select **Echo 复读**, then **发送**. You should see a session ID and hear the avatar read the text with moving lips. This test needs neither ASR nor an LLM.

## VRM without an avatar worker

Run either command from the repository root. For the **local preview**, open [the static lab](http://127.0.0.1:8000/) in a browser with access to jsDelivr.

```bash
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

For **live replies**, use Go 1.26, a working TTS endpoint and a dedicated database DSN in `DATABASE_URL`. Use a separate database from any running cored instance. Startup clears the channel session ledger. This example assumes EdgeTTS on the default port.

```bash
go run ./cmd/cored --listen 127.0.0.1:8020 --db "${DATABASE_URL:?set DATABASE_URL}" \
  --tts http://127.0.0.1:8091 --voice en-US-AriaNeural \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --stun= --ice-tcp 127.0.0.1:8444
```

Choose an unused pool range. `--worker-pool` allows startup with zero workers. A fixed `--worker` waits for a healthy worker. Use the [Quickstart](./quickstart) to create a channel with `"audio_only": true` via the admin API on `127.0.0.1:9080`. For the example slug, open [the live lab](http://127.0.0.1:8020/?slug=avatar-lab). The mode is fixed at publication. An ordinary video channel or a raw `/offer` still requires a worker.

## Production bring-up

The full stack serves 2D video and the admin console. Start in the repository root.

```bash
cd deploy/compose
test -f .env.prod || cp .env.prod.example .env.prod
```

Replace example paths and secrets before starting. The full file requires `QWEN_RT_URL`, `QWEN_RT_KEY`, `POSTGRES_PASSWORD`, `IDLE_IVF` and `ACTIONS` even when selecting individual services. Provide the referenced clips, certificates, MuseTalk checkout, models, baked avatar, ASR model cache and host paths. The example assumes a host LLM for local chat. Protect the Docker socket mounted into cored. It grants host-level control.

| Setting | Purpose |
|---|---|
| `MATERIAL_ROOT`, `MUSETALK_*`, `POOL_WORKERS_DIR`, `POOL_GEN_DIR` | Keep the engine materials visible at their absolute host paths. Point the pool directories at this checkout's `workers/` and `gen/`. |
| `MUSETALK_GPU`, `ASR_GPU`, `CORED_GPUS` | Select CDI devices. cored defaults to `all` for GPU capacity reporting. |
| `CORED_HTTP_PORT`, `CORED_TLS_PORT`, `ADMIN_TLS_PORT` | Visitor HTTP, visitor HTTPS and admin HTTPS. Production defaults to 8020, 8443 and 9443. |
| `WORKER_POOL`, `ASR_ADDR`, `TTS_URL`, `VOICE` | cored probes the pool range and connects to ASR and speech synthesis at these addresses. Match the voice to the provider. |
| `POSTGRES_*` | Full Compose builds `--db` at `127.0.0.1` from these settings. For a remote database, change the cored `--db` argument. Setting `PL_DB_DSN` alone has no effect here. |

Use an existing PostgreSQL instance with pgvector or start a **new** one with the `db` profile. Skip the first command for an existing instance. Never share a data directory between two PostgreSQL servers.

```bash
docker compose --env-file .env.prod -f docker-compose.full.yml --profile db up -d --wait postgres
docker compose --env-file .env.prod -f docker-compose.full.yml up -d --build cored musetalk asr tts-edge
docker compose --env-file .env.prod -f docker-compose.full.yml ps
docker compose --env-file .env.prod -f docker-compose.full.yml logs cored
```

The named services start one MuseTalk worker. A plain full-stack `up` also includes `musetalk2` and `avatartrain` (requires the FlashHead base image). Qwen3-TTS uses profile `qwen-tts` and shares the default port with EdgeTTS. Redis is optional and unused by cored.

Look for `store: connected, schema up to date` and `admin HTTPS on`. Visit `https://<host>:9443/` over your admin network. On a new database, use the `initial admin` log entry once and change the password immediately. Keep logs private. Check worker availability in the console before testing `https://<host>:8443/`. With an empty pool the admin interface works while video offers return HTTP 503.

You can also check component status on the host using an admin bearer token. Saved console settings for LLM and TTS override startup flags, which override built-in defaults.

```bash
curl -fsS http://127.0.0.1:9080/api/v1/health -H "Authorization: Bearer $ADMIN_TOKEN"
```

## Optional protections

### Restrict worker access

In `.env` or `.env.prod`, set `MYNAH_WORKER_BIND=127.0.0.1` on a single host. Use a bare IPv4 or IPv6 address without brackets or port. Unset or empty keeps FlashHead, MuseTalk, wav2lipLS, ASR and turn gRPC on `[::]` and EdgeTTS HTTP on `0.0.0.0`. ASR's auxiliary HTTP endpoint and `avatartrain` default to loopback independently.

These inference ports have no caller authentication. For a split deployment, bind each remote worker to a private IP and allow only the cored host through the firewall. Both stacks pass the variable to their supported workers and cored, which forwards it to new pool workers. Recreate cored and affected workers, including existing dynamic workers, after a change. cored's own listeners and dial targets stay unchanged. Check `AVATAR_ADDR`, `WORKER_POOL`, `ASR_ADDR`, `TURN_ADDR` and `TTS_URL` as applicable.

### Require visitor session tokens

After updating clients, pass `--require-session-token` to cored. In Compose, append `- --require-session-token` to the existing `cored.command` list and recreate cored. The flag defaults to off. With it off, anyone who knows a live session ID can control it.

When enabled, successful `/offer` and `/channel/offer` responses include `session_token` alongside `sessionid`, including for audio-only channels. Send both fields in the JSON body of `/human`, `/interrupt_talk`, `/is_speaking`, `/action` and `/set_audiotype`. Missing, invalid or expired credentials return HTTP 401. Use HTTPS, keep the session token in memory only, discard it on disconnect or failed negotiation and exclude it from URLs and logs.

Channel admission still uses the channel's own rules and optional `token`. It cannot authorize session controls. The raw `/offer` remains open. Restrict it at your gateway when exposing only published channels.

### Limit MuseTalk bake paths

Set `MYNAH_MUSETALK_BAKE_ROOT` in `.env.prod` to an existing, dedicated absolute directory, usually the value of `AVATAR_BAKES_DIR`. Unset or empty preserves unrestricted paths. Use a canonical path distinct from other mounts, without colons or `..`, and never use `/`. The catalog may equal the root or sit below it. Every avatar, including `MUSETALK_AVATAR_DIR`, must resolve strictly below it. Keep uploads and scratch separate in `AVATAR_BAKE_WORK_DIR`.

Full Compose mounts the same absolute path read-only for serving workers and read-write for cored. cored passes the setting to new MuseTalk workers and mounts the root read-write for one-shot bake jobs. Set it consistently for standalone jobs too. Recreate cored and all existing MuseTalk workers, including dynamic ones, after changing it.

Use real output directories. Checks reject escaping paths and the bake runner rejects absolute symlinks under the root. Limit writes to trusted publishers. Path checks cannot make untrusted pickle files safe or stop a concurrent writer from swapping files.

## TLS

For LAN or public access, install a trusted certificate covering the actual hostname in the repository's `tls/` before starting cored. Set `CORED_TLS_CERT` and `CORED_TLS_KEY` relative to `/app`. Production defaults to `tls/server.fullchain.crt` and `tls/server.key`. Both HTTPS listeners use this pair. The following example uses acme.sh with DNS validation.

```bash
acme.sh --issue --dns dns_cf -d your.domain --keylength ec-256
acme.sh --install-cert -d your.domain --ecc \
  --fullchain-file /path/to/mynah/tls/server.fullchain.crt \
  --key-file       /path/to/mynah/tls/server.key \
  --reloadcmd "docker restart mynah-cored"
```

Certificates load at startup. Restarting cored disconnects live sessions. Microphone capture requires a secure origin.

## GPUs and the engine pool

One avatar worker serves one live video session at a time. The console's **Local services** page shows capacity per GPU and lets you compose the pool (`POST /api/v1/avatar/pool`). See [Hardware](./hardware) for measured VRAM usage.

## Upgrading

From `deploy/compose`, rebuild and recreate cored after updating the checkout. Database migrations run automatically on startup.

```bash
git pull
docker compose --env-file .env.prod -f docker-compose.full.yml up -d --build --force-recreate cored
```

## Backup

Back up PostgreSQL with `pg_dump`. Archive the configured avatar catalog, idle and action assets, and any other locally produced training artifacts.

## Ports and firewalls

| Default production port | Access |
|---|---|
| 8443 | Visitor HTTPS and WebRTC signaling |
| 9443 | Admin HTTPS, restrict to a VPN or admin allowlist |
| 8020, 9080 | Visitor and admin HTTP, keep private |
| 8091, 94xx, 5432 | Speech, workers and database, keep private |

WebRTC media needs a working ICE path as well as signaling. The default uses UDP host candidates and public STUN. The `turn` service detects speech turns. It provides no WebRTC TURN relay.
