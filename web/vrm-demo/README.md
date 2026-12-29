# Mynah avatar lab

Local mode needs no build, model download, Mynah session, avatar worker or server
GPU. It uses WebGL 2 and fetches pinned JavaScript modules from jsDelivr. Start
in the repo root with Python 3.

```sh
python3 -m http.server 8000 --bind 127.0.0.1 --directory web/vrm-demo
```

Open [the demo](http://127.0.0.1:8000/) in desktop Chrome or Edge. Use HTTP on
loopback (or HTTPS) so ES modules and microphone permissions work. Opening
`index.html` as a local file is unsupported. If WebGL 2 or the CDN is unavailable,
the preview shows an error and the audio meters still work.

1. **Play demo** loops five synthesized pulses with quiet gaps. Start at low
   speaker volume. Watch Pip's mouth and the strongest weights cycle through
   `aa`, `ih`, `ou`, `ee`, `oh`. The mouth should close between pulses.
2. Press **Stop** during a pulse. Playback should cut off, the level should fall
   to silence and `closed` should read 1.00 on the next frame. Try **Audio file**
   with a short local recording you have rights to use, or **Microphone** and
   make a sound, then pause. Mic input is analysed silently. Switching sources
   stops the previous input. Stop releases the mic.
3. **Load model** picks a trusted, self-contained `.vrm`, `.glb` or `.gltf`.
   Check the binding count under the filename and repeat the pulse test.
   Embedded resources only. Use uncompressed, front-facing (+Z) glTF with
   named vowel morphs or `jawOpen`. Plain glTF without mouth targets still
   renders. **Reset** restores the animated procedural avatar.

The level is RMS in dBFS. FPS counts submitted frames. The delay estimate uses
only the demo signal and reports the P95 from scheduled pulse to a frame with
at least 25% commanded opening. The sample count `n` covers up to 50 detected
openings. It cannot measure what the viewer hears or sees.
A quiet room, foreground tab and a small model make comparison easier.

Files stay in the browser and are decoded in memory. Pip is built in code.
You are responsible for rights to any model and audio you load. No third-party
character is supplied or endorsed. See the [design and measurement notes](../../docs/design/vrm-browser-avatar-prototype.md)
for the worker-free session design, dependency licenses and limitations.

## Live replies

Use a dedicated cored instance with a configured speech provider and a database.
For example, set `DATABASE_URL` to your PostgreSQL DSN and use an empty pool.

```sh
go run ./cmd/cored --listen 127.0.0.1:8020 --db "$DATABASE_URL" \
  --worker-pool 127.0.0.1:9414-9419 --web web/vrm-demo \
  --stun= --ice-tcp 127.0.0.1:8444
```

Publish through the admin API with an admin bearer token. This example
creates a public test channel on the loopback instance.

```sh
curl -fsS http://127.0.0.1:9080/api/v1/channels \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"name":"Avatar lab","slug":"avatar-lab","audio_only":true,"max_concurrent":1,"greeting":"Welcome"}'
```

The console's share link still targets the video visitor page. For the example
above, open [the live lab](http://127.0.0.1:8020/?slug=avatar-lab). For a
token-protected channel, use its slug and append `&k=VISITOR_TOKEN` with the
channel's visitor token. Keep admin credentials out of the lab URL.

1. Click **Connect**. Check that the greeting plays once and the mouth moves.
   The lab receives one WebRTC audio track. It sends no microphone or video.
2. Enter a long line and press **Speak** to send the text for speech synthesis.
   Press **Interrupt** mid-sentence. Playback should stop locally, then
   `closed` should read 1.00 on the next frame. **Speak** again and check that
   playback and mouth motion resume together.
3. With the example's one-session limit, **Connect** in a second tab should
   report HTTP 429. **Stop** or selecting a local source in the first tab
   disconnects it. Retry in the second tab after the server releases the slot.

Run the mapping and simulated channel tests with Node and no npm install.

```sh
node --test web/vrm-demo/*.test.mjs
```

## If the browser cannot reach jsDelivr

With npm access or a warm npm cache, serve a temporary copy with the same
modules on loopback. This leaves the checkout untouched. From the repo root,
run the following and open [the local copy](http://127.0.0.1:8001/).

```sh
preview=$(mktemp -d)
cp web/vrm-demo/*.mjs web/vrm-demo/style.css "$preview/"
sed -e 's|https://cdn.jsdelivr.net/npm/three@0.180.0/|./node_modules/three/|g' \
    -e 's|https://cdn.jsdelivr.net/npm/@pixiv/three-vrm@3.4.2/|./node_modules/@pixiv/three-vrm/|g' \
    web/vrm-demo/index.html > "$preview/index.html"
npm install --prefix "$preview" --prefer-offline --ignore-scripts --no-audit --no-fund three@0.180.0 @pixiv/three-vrm@3.4.2
python3 -m http.server 8001 --bind 127.0.0.1 --directory "$preview"
```

For live replies, pass `--web "$preview"` to cored and use its port.
