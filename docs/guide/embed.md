---
title: Embed the visitor widget / SDK
---

# Embed the visitor widget / SDK

The standard visitor page and SDK both request video. For [audio-only channels](./channels#audio-only), use the VRM lab or a custom WebRTC client.

## Level 0: a link

Publish a [channel](./channels) and send the URL. Works on phones; no app.

## Level 1: an iframe

These examples assume [HTTPS](./deploy#tls) on the visitor port `8443`. Use your deployment's visitor URL.

```html
<iframe src="https://your-mynah:8443/channel/sales?k=TOKEN"
        allow="microphone; autoplay" style="width:100%;height:100vh;border:0"></iframe>
```

Use the channel's domain allowlist in 发布管理 to restrict which origins can submit offers. The `allow` attribute lets the iframe request microphone access.

## Level 2: the SDK

With the default `--web web/user`, cored serves the browser SDK at `/sdk/mynah.js` (global `MynahSDK`), a minified build at `/sdk/mynah.min.js` and a runnable example at `/sdk-example.html`. The legacy `/sdk/personalive.js` name still works. The ES module source lives in `web/sdk/`. The SDK renders the avatar into an element, keys out the green screen onto a transparent canvas, and exposes events and **abilities** so the digital human can act inside your page.

```html
<div id="stage" style="width:480px;height:720px"></div>
<script src="https://your-mynah:8443/sdk/mynah.js"></script>
<script type="module">
  const human = new MynahSDK.Mynah({
    endpoint: "https://your-mynah:8443",
    slug: "sales",        // published channel
    token: "TOKEN",       // only for token-mode channels
    mic: true,            // ask for the microphone
    chroma: true,         // transparent canvas instead of green
    bg: "",               // or a background image URL
  });
  human.mount(document.getElementById("stage"));
  human.on("subtitle", ({ text }) => console.log("avatar:", text));
  human.on("user",     ({ text }) => console.log("visitor:", text));
  human.on("state",    (s) => console.log(s.state));   // idle | listening | thinking | speaking
  await human.connect();
  await human.say("您好，欢迎光临。");    // speak verbatim
  // Or use human.ask("今天有什么优惠？") to ask the configured brain.
</script>
```

The SDK's `token` option is the channel access key (`?k=` in a share link). If the offer returns a `session_token`, the SDK keeps it in memory for that connection and sends it automatically with `say()`, `ask()` and `interrupt()`.

### API

| Method | Does |
|---|---|
| `mount(el)` | render into `el` (transparent canvas when `chroma` is on) |
| `connect()` / `disconnect()` | open / close the WebRTC session |
| `say(text)` | speak verbatim |
| `ask(text)` | answer through the configured brain; may trigger abilities |
| `interrupt()` | stop speaking now |
| `mic(on)` | mute / unmute the microphone track without renegotiating |
| `on(event, cb)` / `off(event, cb)` | events: `connected`, `disconnected`, `state`, `subtitle`, `user`, `tool`, `error` |
| `ability(def)` / `removeAbility(name)` | register a function the model can call |

### Abilities: let the avatar drive your page

```js
human.ability({
  name: "goto_page",
  description: "Open a page on the big screen when the visitor asks to see a product line.",
  parameters: { type: "object", properties: { page: { type: "string" } }, required: ["page"] },
  blocking: false,
  run: ({ page }) => router.push(page),
});
```

The model sees the description, decides when to call it, cored relays the call to your page over the data channel, your `run` executes, and if `blocking` is true its return value is fed back into the answer (the avatar says a short filler while it waits). This is how a digital guide switches slides or looks up an order without any server-side change.

### Custom element

The same thing declaratively:

```html
<script defer src="https://your-mynah:8443/sdk/mynah.js"></script>
<mynah-avatar endpoint="https://your-mynah:8443" slug="sales" token="TOKEN">
  <mynah-ability name="goto_page" description="Open a page on the big screen"
                       parameters='{"type":"object","properties":{"page":{"type":"string"}}}'></mynah-ability>
</mynah-avatar>
```

## Level 3: raw HTTP

1. **Open a session.** Send the WebRTC offer as JSON with `"type":"offer"` and `sdp` to `POST /offer`. For a published channel, use `POST /channel/offer` and add `slug`. Include `token` if the channel requires an access key.
2. **Read the answer.** Both routes return `"type":"answer"`, `sdp` and `sessionid` at the top level on success. When cored runs with [`--require-session-token`](./deploy#require-visitor-session-tokens) (off by default), both also return `session_token`. The public display settings from `GET /channel/{slug}/config` are also unwrapped JSON.
3. **Control the session.** Send `sessionid` and, if issued, `session_token` in the JSON body of each POST to `/human`, `/interrupt_talk`, `/is_speaking`, `/action` and `/set_audiotype` (a placeholder). With enforcement on, missing, invalid or expired credentials return HTTP 401.

For example, poll `POST /is_speaking` with `{"sessionid":"100001","session_token":"…"}`, using the values from the answer. The control returns `{"code":0,"data":false}` when the avatar is silent or `{"code":-1,"msg":"invalid session token"}` on an authorization failure. Check the HTTP status before parsing JSON. Rate limits can return HTTP 429 with plain text.

## Agents

See the [DeepSeek Harness plugin guide](./agents) for agent tools and their session access requirements.
