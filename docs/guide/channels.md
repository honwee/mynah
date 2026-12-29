---
title: Publish a channel
---

# Publish a channel

Publishing saves a snapshot of your console settings. The console creates video channels with a visitor page at `/channel/<slug>`. For a browser-rendered avatar, publish an [audio-only channel](#audio-only) through the admin API.

<img src="/screens/publish.png" alt="Publish page" style="border:1px solid #e5e7eb;border-radius:8px">


<img src="/screens/visitor-start.jpg" alt="What a visitor sees before pressing Start" style="border:1px solid #e5e7eb;border-radius:8px">


## Publish in one minute

1. Configure the avatar, voice, model, system prompt, knowledge base and brain mode.
2. Go to **Publish → Publish current config**. Enter a URL slug and a display name.
3. Choose **Public link** or **Token link**. A token link includes `?k=<token>`. You can rotate the key at any time. Optionally restrict access by domain or IP range (CIDR).
4. Set the concurrency limit. Enabled video channels count toward the total worker quota and, for avatars tied to a specific engine, that engine's quota.
5. Publish. Copy the share link.

## Audio-only channels {#audio-only}

The [live VRM lab](./quickstart#live) renders the avatar in the browser. Live replies still need cored, PostgreSQL and a speech provider. Audio-only sessions use no avatar workers and consume no worker quota.

1. As an admin, send `POST /api/v1/channels` with `name`, `slug` and `"audio_only":true` (default `false`). PATCH and republish preserve the mode. To switch modes, create a channel with a new slug.
2. Run cored with `--web web/vrm-demo`. For a public channel (the default), open `/?slug=<slug>` on the visitor host. For `"access_mode":"token"`, use `/?slug=<slug>&k=<access_token>`. The value of `k` is the channel access key. Keep admin and session credentials out of the URL.

The console's share link still points to `/channel/<slug>`. The lab directory does not include that page. The standard visitor page in `web/user` and the current SDK both request video, so an audio-only channel rejects their offers with HTTP 400.

For [custom clients](./embed#level-3-raw-http), send the offer to `POST /channel/offer` with `slug` and, for token access, the channel key in `token`. The SDP must have one active audio section that can receive Opus (`recvonly` or `sendrecv`) and no video. A WebRTC data channel is optional. The server negotiates only Opus. Domain and CIDR restrictions and the `max_concurrent` limit (default 1) still apply.

## What is frozen, what is live

| Frozen at publish (snapshot) | Live settings and content |
|---|---|
| model, system prompt, streaming | brand name, logo, background image, theme color |
| TTS voice (or the cloud voice in Qwen-brain mode) | description, suggested questions |
| brain mode, video avatar binding | enabled / disabled, access token |
| RAG settings | knowledge base *contents* |

**Republish** refreshes the model, voice, brain and RAG settings and increments the version. It preserves the video avatar binding unless you explicitly send `avatar` in the republish request. Active sessions keep their original snapshot.

### Change a video channel's avatar

Leaving the avatar blank at creation saves the current global choice. To change it without republishing, start cored with `--allow-channel-avatar-edit` (off by default). **Channel settings** shows the selector only when `GET /api/v1/features` returns `true` for `data.features.channel_avatar_edit`. Otherwise `PATCH /api/v1/channels/{id}` ignores `avatar`.

Avatar changes apply only to new sessions. Choose an avatar or select **Follow global settings** (`{"avatar":""}`) to clear the binding. With no binding, each new session uses the global avatar selected at connection time.

With editing enabled, cored checks the target engine and total pool quota when you enable a video channel, raise an enabled channel's limit or switch its engine. An engine switch can exceed quota (HTTP 409) even if you lower the limit.

## Branding and background

- **Brand name / logo** replace the Mynah mark in the top bar. Leave the logo empty to show the built-in mark.
- **Background image** enables green-screen keying on the video visitor page. The browser replaces the green backdrop with your image using the shared `avatar.chroma` settings saved in the playground. Leave the image blank to show the original video.
- A preset background ships at `/assets/bg/studio.jpg` if you want something neutral right away.

## Capacity and politeness

At the channel limit, `/channel/offer` returns HTTP 429. A video channel also returns HTTP 503 when no compatible worker is free. Offers and visitor controls are rate-limited per IP by default (`--visitor-rate-limit`).

## For integrators

- For video channels, embed the visitor page in an `<iframe>` or use the [SDK](./embed) with the same slug and optional channel key.
- Domain restrictions check the offer's `Origin` host, falling back to `Referer`. CIDR restrictions check the IP address connecting to cored.
- Public `GET /channel/<slug>/config` includes `audio_only`, branding, actions and keying parameters. It omits the channel key and system prompt.

## API

`POST /api/v1/channels` to publish, `PATCH /api/v1/channels/{id}` for live fields, `POST …/republish`, `POST …/rotate-token`, `DELETE`. Details in the [Admin API](/api/admin-api).
