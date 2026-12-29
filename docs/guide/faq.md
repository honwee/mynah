---
title: FAQ
---

# FAQ

## Getting it running

**The page says the microphone is unavailable.** Browsers only expose the microphone on a secure origin. Use the HTTPS port (8443 / 8455), accept the self-signed certificate or install a real one ([Deploy → TLS](./deploy#tls)). `http://127.0.0.1` also counts as secure for local testing.

**"all avatars busy" / "数字人正忙" (HTTP 503).** No compatible avatar worker is free for this video session. Check that the required engine is running. Wait for a session to end or add a worker for that engine under **本地服务 → 引擎池组合** (Services → Engine pool). The playground shares the pool with visitors.

**Where is the admin password?** Printed once in the cored log when the database is first initialized: `docker compose logs cored | grep "initial admin"`. You must change it on first login.

**`docker compose up` aborts naming a variable.** Filesystem paths in `.env` have no defaults on purpose. Set the named variable to a real directory on your host.

**GPU not visible in the container.** Enable CDI: `sudo nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml`, re-run after adding or removing GPUs.

**EdgeTTS says nothing / errors.** It needs outbound internet to Microsoft. Air-gapped? Use [Qwen3-TTS](./tts) locally.

**Model downloads are slow or blocked.** Defaults use China-friendly mirrors (`HF_ENDPOINT=https://hf-mirror.com`, ModelScope). Outside China set `HF_ENDPOINT=https://huggingface.co`.

## Using it

**How many people can talk to it at once?** Each channel allows up to `max_concurrent` simultaneous sessions. Video also requires one compatible [avatar worker](./hardware) per session. [Audio-only channels](./channels#audio-only) skip the worker quota. Both modes return HTTP 429 (`channel at capacity`) when the channel is full.

**Can it run without a server GPU?** The [VRM preview](./quickstart#preview) runs in the browser without cored. The [live VRM lab](./quickstart#live) needs cored, PostgreSQL and a speech provider, and can run with an empty avatar worker pool. For video, point `AVATAR_ADDR` at a [remote worker](./quickstart#path-c-no-gpu) in dev Compose.

**How do I give it my company's knowledge?** Upload `.txt` / `.md` to a [knowledge base](./knowledge) and enable RAG. It answers from your documents; it can still be wrong, so test with 检索测试 and keep the system prompt honest about limits.

**Does it work on phones?** Yes, in the mobile browser, no app. Microphone permission is asked on first use.

**Can I put it in my own website?** For video, [embed the visitor page or use the SDK](./embed), including its custom element. Both request video. For [audio-only channels](./channels#audio-only), use the VRM lab or a custom WebRTC client.

**Can it make gestures?** The video channel page shows buttons for available baked gestures. Custom clients can call `POST /action` with `action`, `sessionid` and, if issued, `session_token`. The SDK has no gesture method. Audio-only sessions have no server-side clips.

**Can I interrupt it?** With voice input enabled, you can interrupt by speaking. In the SDK, call `interrupt()`. The live VRM lab receives audio only, so use its **Interrupt** button.

## Licensing and business

**Is it really free for commercial use?** Apache-2.0 for the code. Default engines are chosen for commercially usable licenses (FlashHead Apache-2.0, MuseTalk MIT, self-trained wav2lipLS; InsightFace replaced by MediaPipe). Non-commercial components were removed. See LICENSING.md.

**Is there a watermark or a usage phone-home?** No.

**Can I train an avatar of a real person?** With their consent. The console asks for it; the policy is in [Compliance](/compliance).

**How does the project make money?** Deployment, avatar production, knowledge base integration and support contracts. The code stays open; if the maintainers vanished tomorrow you would still have everything.

**How does this relate to LiveTalking?** LiveTalking is an excellent engine framework; Mynah's author worked with its author on OEM projects. Mynah open-sources the layer that usually sits above the engine: console, channels, knowledge base, concurrency, engine pool. Different layer, no conflict.
