# Cloud images (AutoDL / UCloud 优云智算) — how the one-command images are built

A visitor picks the **Mynah** image, the instance boots, they run
`~/mynah/mynahctl start`, open an SSH tunnel and talk to Luna in a browser.
Same recipe on both platforms; `bootstrap.sh` is the recipe, `mynahctl` is
what runs on the image.

## Platform facts that shaped the recipe

| | AutoDL | UCloud 优云智算 |
|---|---|---|
| Instance type | Docker container, no Docker inside | container ("基础镜像" line), no Docker inside |
| What an image saves | **system disk only, 30 GB**; `/root/autodl-tmp` (data disk) is not saved | layered image; 100 GB system disk free, size is not the constraint |
| Reaching the browser | no public IP; one HTTP port via 自定义服务; SSH in | public IP with TCP port mapping, or SSH |
| UDP to the instance | none | not relied on |

Consequences:

- **Native install**, one conda env (`mynah`, py3.10) for FlashHead + SenseVoice
  + Smart Turn + EdgeTTS — torch is the bulk of every env, so one copy.
- **FlashHead Lite weights only** (`Model_Lite` + `VAE_LTX` + wav2vec, ~8.4 GB)
  instead of the full 15 GB snapshot the compose setup pulls.
- **PostgreSQL 16 + pgvector from conda-forge** at `/opt/mynah/pg`, run as the
  `mynah` system user (Postgres refuses root; `/root` is 0700 so it lives
  under `/opt`).
- **LLM** = ollama + `qwen2.5:7b-instruct-q4_K_M`. On AutoDL it is pulled on
  the first `mynahctl start` into `/root/autodl-tmp/mynah-llm` (`--llm
  firstrun`, default) because 4.7 GB more does not fit the 30 GB system disk
  next to the engine. On UCloud build with `--llm bundled`.
- **WebRTC over TCP through the SSH tunnel**: cored runs with `--ice-tcp
  :8444 --ice-nat-ip 127.0.0.1`, so the browser gets a passive TCP host
  candidate at 127.0.0.1:8444 and the tunnel carries the media. With a public
  IP and a forwarded TCP port set `ICE_NAT_IP` to that IP instead.

Footprint, measured in the validation container (2026-10-12): conda env
6.6 GB, FlashHead Lite weights ≈ 8.4 GB, ASR models 0.9 GB, ollama runtime
2.1 GB, Postgres 0.15 GB — about 18 GB before the LLM, which is why the 4.7 GB
model goes to the data disk on AutoDL.

Validation also covered the SSH-tunnel path end to end from a laptop: the
browser's selected ICE pair was `tcp/host 127.0.0.1:8444`, 25 fps video, zero
audio loss. Two findings baked into the scripts: the first-run model download
uses a single-file GGUF from ModelScope (registry.ollama.ai throttles to ~200
KB/s from China after a few GB), and pion must gather loopback candidates for
the TCP mux to accept tunnelled connections (`internal/rtc/ice.go`).

## Building the image

On a fresh instance from a plain CUDA 12 / Ubuntu 22.04 base (Miniconda is
detected or installed):

```bash
git clone https://github.com/honwee/mynah.git ~/mynah/src     # or https://gitcode.com/honwee/mynah
bash ~/mynah/src/deploy/cloud/bootstrap.sh                   # AutoDL
bash ~/mynah/src/deploy/cloud/bootstrap.sh --llm bundled     # UCloud
~/mynah/mynahctl start && ~/mynah/mynahctl status             # verify the build
```

Knobs: `MYNAH_VERSION` (release to fetch cored + presets from), `MYNAH_CORED_BIN`
(use a local build), `GH_PROXY` (ordered GitHub proxy prefixes, empty for
direct downloads), `HF_ENDPOINT`, `PIP_INDEX_URL`, `TORCH_INDEX_URL`,
`MYNAH_SEED_FH_MODELS` / `MYNAH_SEED_MODELSCOPE` (reuse weights already on disk).

### Preparing an image for capture

**Use a disposable builder only.** Both modes stop services, destroy the
PostgreSQL cluster and password, and remove TLS keys, logs, PID files,
temporary files and shell history. Choose one mode after verifying the build.

- `~/mynah/mynahctl prepare-image` (default) clears any pending marker and
  immediately creates an empty cluster. **All clones inherit the same
  PostgreSQL password.**
- `~/mynah/mynahctl prepare-image --defer-db-init` leaves an empty
  `$PREFIX/.pg-init-pending` marker. Each clone creates its own cluster and
  password on first start. Existing installations receive no automatic rotation.

**Older installed controllers silently ignore `--defer-db-init` and run the
default cleanup.** The Bash commands below check the installed controller
against your updated checkout, then prepare and verify a deferred image
using the default paths. Capture only if you see `Deferred database checks passed`.

```bash
grep -Fq -- '--defer-db-init' ~/mynah/mynahctl &&
  cmp -s ~/mynah/src/deploy/cloud/mynahctl ~/mynah/mynahctl &&
  ~/mynah/mynahctl prepare-image --defer-db-init &&
  (
    . ~/mynah/env &&
    [[ -f "$PREFIX/.pg-init-pending" && ! -s "$PREFIX/.pg-init-pending" &&
       ! -L "$PREFIX/.pg-init-pending" &&
       ! -e "$PREFIX/.pgpass" && ! -L "$PREFIX/.pgpass" &&
       ! -e "$PREFIX/tls/cored.key" && ! -e "$PREFIX/.firstboot-done" &&
       ! -e "$PG_DATA" && ! -L "$PG_DATA" ]]
  ) && echo 'Deferred database checks passed'
```

`PG_DATA` defaults to `/opt/mynah/pgdata`. If the version check fails, rerun
the updated `bootstrap.sh` and repeat the checks. Bootstrap skips database
and TLS initialization while the marker is pending. Keep the builder stopped.
After any changes or test start, prepare again in the chosen mode and recheck
before capture.

Review `~/mynah/env` and `~/.ssh` for personal secrets. Remove AutoDL's
`authorized_keys2` last from your current session. Click **保存镜像** (AutoDL)
or **制作镜像** (UCloud). Publish with the text in `autodl.md` / `ucloud.md`.

### First start and recovery

On a deferred clone, `~/mynah/mynahctl start` generates a random password in
`$PREFIX/.pgpass` (mode `0600`) and runs `initdb` with SCRAM authentication.
The marker then reads `initialized` until the `mynah` database is ready.
The controller removes the marker on success and reuses the password and
cluster across restarts. In both modes, first start separately generates
the admin password, JWT secret and TLS certificate. Luna selection uses
its own `.firstboot-done` marker.

If startup fails, check the error and PostgreSQL log (default
`/opt/mynah/pg.log`). An unexpected listener or inconsistent files stop
deferred initialization without replacing the cluster. If database creation
failed after `initdb`, fix the cause and retry `start` to reuse the cluster
and password. Interrupted `initdb` may need manual recovery. Without a marker,
bootstrap also stops if it finds an incomplete installation. Preserve the
data, password and marker for diagnosis and restore a matching cluster and
password from backup if needed. Never delete them or run `prepare-image`
on a valuable instance.

### Optional SHA-256 verification

Set any of these environment variables before running `bootstrap.sh`. An unset
or empty variable skips verification for that artifact.

| Variable | Bytes to hash |
|---|---|
| `MYNAH_CORED_SHA256` | `cored-linux-amd64` for `MYNAH_VERSION`, or your `MYNAH_CORED_BIN` binary |
| `MYNAH_PRESETS_SHA256` | `mynah-presets-<version>.tar.gz` for `MYNAH_VERSION` |
| `MYNAH_MINICONDA_SHA256` | `Miniconda3-py310_24.9.2-0-Linux-x86_64.sh` |
| `MYNAH_OLLAMA_SHA256` | `ollama-linux-amd64.tar.zst` for `OLLAMA_VERSION` |

Get each digest through a trusted channel independent of the download mirror.
Use a verified upstream checksum or run `sha256sum` on a known-good copy of
the exact file and take the first field. Mynah does not publish a signed
checksum manifest. A matching digest verifies file integrity against your
pin without authenticating the publisher.

For example, with trusted release digests in `CORED_DIGEST` and `PRESETS_DIGEST`,
use `:?` to stop the shell if either value is missing or empty.

```bash
MYNAH_CORED_SHA256="${CORED_DIGEST:?}" \
MYNAH_PRESETS_SHA256="${PRESETS_DIGEST:?}" \
  bash ~/mynah/src/deploy/cloud/bootstrap.sh
```

Before any downloads, bootstrap checks that each supplied pin contains exactly
64 hexadecimal characters (either case). Bootstrap uses Linux `sha256sum`
to verify each pinned download before installation, execution or extraction.
On a mismatch it discards the file and stops. All four downloads use a private
staging directory under `<prefix>/bin`. Retries can resume a transfer across
proxies within a run. Bootstrap removes partial downloads on exit.

A cored pin also applies when reusing `<prefix>/bin/cored` or supplying
`MYNAH_CORED_BIN`. Bootstrap removes a cached binary on a digest mismatch
and leaves your `MYNAH_CORED_BIN` source file intact. Pinning cored disables
the Go build fallback, even if every download attempt fails.

The other pins only cover new downloads. Bootstrap skips already extracted
presets, an existing conda installation and an installed Ollama runtime.
These pins also leave the FlashHead source clone, model downloads (including
the first-run LLM) and pip/conda dependencies unchecked.

## What `mynahctl start` does

pg → tts-edge → asr → turn → avatar (FlashHead, `FLASHHEAD_COMPILE=0` for a
15 s cold start) → ollama (pulls the model on first run) → cored. Each step
waits for its port. Ports, GPU index, LLM, `ICE_NAT_IP` live in `~/mynah/env`.
cored is started with the Luna/Nova idle loops and gesture clips from
`~/mynah/presets` (release asset `mynah-presets-<version>.tar.gz`) and the
console database; service start/stop from the console is disabled
(`--docker-socket=`), `mynahctl` does that here.
