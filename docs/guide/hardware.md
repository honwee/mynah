---
title: Hardware & engines
---

# Hardware & engines

The [local VRM preview](./quickstart#preview) renders in the browser without cored. The [live VRM lab](./quickstart#live) uses an `audio_only` channel and needs cored, PostgreSQL and a speech provider. Neither path needs an avatar worker.

The figures below apply to **server-rendered video**. Each session holds one compatible worker. The console's **Local services** page estimates capacity for your GPU using steady-state measurements from an RTX 4090.

| profile | avatar engine | VRAM | fits on |
|---|---|---|---|
| Lightest | wav2lipLS ≈ 2 GB + ASR 1.4 GB, EdgeTTS 0 | ≈ 3.5 GB | any 6 GB card |
| Quality | FlashHead ≈ 6.6 GB or MuseTalk 1.5 ≈ 7.7 GB, + ASR | ≈ 8–9 GB | 12 GB card, one live session |
| Pool | 2 × MuseTalk + ASR | ≈ 17 GB | 24 GB card, 2 sessions |
| No local GPU | [Remote avatar worker](./quickstart#path-c-no-gpu) + cloud LLM/TTS | 0 locally | laptop / VPS |

Keep `FACE_SIZE=256` for `deploy/setup/wav2lipls.sh` to download the public
`wav2lipls-256.pth`. The worker uses **192px** for this checkpoint and logs
the override. Supply a baked avatar with 192px square face crops or 256px
crops, which the worker downsizes in memory. Request 384 weights from the
community group or mynah@au56.com.

Pick by what matters: wav2lipLS is the cheapest to run and the lowest fidelity;
MuseTalk is the most robust to arbitrary source videos; FlashHead needs only a
single portrait (no bake) but is a 512² head-and-shoulders model.

## Latency (measured)

Public demo host, one RTX 4090, Qwen realtime brain, 2026-10-11. "Turn end" is when turn-taking commits the visitor's utterance.

| Metric | MuseTalk 1.5 (512) | FlashHead half-body (720×1280) |
|---|---|---|
| Turn end → first reply audio from the brain | 1–170 ms | 1–170 ms |
| Turn end → first lip-synced audio from the engine | 0.40–0.72 s | 0.86–1.15 s |
| Engine: audio arrival → first frame (of which compute) | 0.32–0.55 s (0.24–0.48 s) | 0.79–0.90 s (0.62–0.76 s) |
| Local brain (LLM + EdgeTTS): request → first audio / first frame | 0.37–0.52 s / 0.73–1.07 s | — |
| Instinct decision: Jev through a proxy / local rules | 0.4–0.85 s / 0 ms | same |
| Viewer packet loss → keyframe (PLI relayed) | ≤ 0.5 s | ≤ 0.5 s |

The engine's first frame trails the first audio by ~1 s on FlashHead and ~0.5 s on MuseTalk. The audio gate holds the first packets for video to keep lips and voice in sync. Replaying a baked idle loop saves avatar inference between turns, but the worker stays assigned until the session closes.
