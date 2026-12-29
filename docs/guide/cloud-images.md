---
title: Cloud images (AutoDL / UCloud)
---

# Cloud images (AutoDL / UCloud)

For people who do not want to install Docker or drivers: rent a 24 GB GPU instance, pick the Mynah image, run one command, open an SSH tunnel, talk to Luna in the browser.

::: tip Positioning: single-node trial build
The image puts every component on one GPU in one instance, for trials, development and demos. Mynah itself is an enterprise-grade, production-oriented architecture (see [Architecture](/guide/architecture)): containerised deployment, worker pools with concurrency quotas, per-channel publishing, knowledge base and instinct layer all live in the same codebase. For production follow the [Deploy](/guide/deploy) guide and run it multi-instance; the configuration and data from the image carry over.
:::

::: tip Where to get it
- **AutoDL**: [CodeWithGPU · honwee/mynah/Mynah](https://www.codewithgpu.com/i/honwee/mynah/Mynah) — search `Mynah` under community images when creating an instance, or launch from that page. Verified on a real RTX 4090 instance (first-boot bootstrap and voice conversation).
- **UCloud**: the community image is in the works; until then, follow the manual steps below on any CUDA 12 / Ubuntu 22.04 base image.
:::

## What is in the image

| Component | Notes |
|---|---|
| FlashHead (Lite weights) | default avatar engine, half-body canvas, about 6.5 GB VRAM |
| Luna / Nova built-in presets | with baked idle breathing and shy / laugh / shake / wink clips |
| SenseVoice + Smart Turn | speech recognition + semantic end-of-turn |
| EdgeTTS | default voice; switch to Qwen3-TTS for cloning |
| qwen2.5:7b via ollama | the brain. Pulled on first start on AutoDL (data disk); bundled on UCloud |
| PostgreSQL 16 + pgvector | console, knowledge base, channel publishing |
| `cored` + console | realtime core and admin, all native, no Docker |

## Usage

```bash
~/mynah/mynahctl start        # starts everything; prints the first console password at the end
```

Browsers cannot reach these instances directly (AutoDL has no public UDP), so open a tunnel from **your own machine** that forwards the visitor page, the console and the WebRTC TCP port together:

```bash
ssh -N -L 8443:127.0.0.1:8443 -L 9443:127.0.0.1:9443 -L 8444:127.0.0.1:8444 -p <port> root@<instance>
```

Open `https://127.0.0.1:8443/` (self-signed certificate, click through), allow the microphone, talk. Console at `https://127.0.0.1:9443/`.

::: tip Why three ports
WebRTC prefers UDP; an SSH tunnel only carries TCP. The image starts cored with `--ice-tcp :8444 --ice-nat-ip 127.0.0.1`, so the browser receives a passive TCP host candidate at 127.0.0.1:8444 and media flows through the tunnel. On a UCloud instance with a public IP, set `ICE_NAT_IP` in `~/mynah/env` to that IP, open the three TCP ports, and skip the tunnel.
:::

Everyday: `mynahctl status | logs <service> | restart | password`; ports, GPU and model live in `~/mynah/env`.

## GPU

24 GB runs the default set (FlashHead ≈ 6.5 GB + 7B model ≈ 5.5 GB + ASR ≈ 1.4 GB). 16 GB works. On 12 GB set `LLM_MODE=none` and point the console at any OpenAI-compatible cloud model.

## Build it yourself (what the image does for you)

Before running `bootstrap.sh`, you can [pin SHA-256 hashes](https://github.com/honwee/mynah/blob/main/deploy/cloud/README.md#optional-sha-256-verification) for `cored`, the Luna/Nova presets, Miniconda and Ollama. Get each hash from a trusted source independent of the mirror and set the corresponding environment variable, such as `MYNAH_CORED_SHA256`. The script skips verification for downloads with an unset or empty pin.

Run these commands on a fresh CUDA 12 / Ubuntu 22.04 instance.

```bash
git clone https://github.com/honwee/mynah.git ~/mynah/src
bash ~/mynah/src/deploy/cloud/bootstrap.sh                    # add --llm bundled on a big system disk (UCloud)
~/mynah/mynahctl start
```

`bootstrap.sh` installs system packages, downloads the `cored` release binary and the Luna/Nova preset clips, and creates a shared conda environment for the workers. It installs and initialises PostgreSQL with pgvector from conda-forge, clones FlashHead and downloads only the Lite weights (~8.4 GB, via hf-mirror). It also fetches SenseVoice from ModelScope, installs Ollama and writes a self-signed certificate and `~/mynah/env`. Downloads go through China mirrors by default and the script resumes when re-run.

::: warning Before capturing an image
Use a disposable instance. `prepare-image` deletes the PostgreSQL cluster and TLS keys. By default, all clones inherit the same database password.

Follow the [image capture checks](https://github.com/honwee/mynah/blob/main/deploy/cloud/README.md#preparing-an-image-for-capture) for `mynahctl prepare-image --defer-db-init` so each clone generates its own password on first start. Older versions of `mynahctl` can silently ignore the flag. Keep services stopped and capture the image only after all checks pass.
:::

## Using the instance as the GPU for a laptop

You can also run only the avatar worker there and keep `cored` and the console on your own machine. Forward 9421 (the FlashHead worker's gRPC port) and set `AVATAR_ADDR=127.0.0.1:9421` locally. See the [remote worker quickstart](./quickstart#path-c-no-gpu).
