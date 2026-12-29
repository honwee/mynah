import test from "node:test";
import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { AudioInput } from "./audio.mjs";
import { rest } from "./visemes.mjs";

const channel = { slug: "test", token: "visitor" };

function lab(t, { config = { audio_only: true }, ice = "complete", command = { code: 0 } } = {}) {
  const requests = [], peers = [], outputs = [], changes = [];
  t.mock.method(globalThis, "fetch", async (path, { body }) => {
    requests.push([path, body && JSON.parse(body)]);
    const reply = path.endsWith("/config") ? config :
      path === "/channel/offer" ? { sdp: "answer", sessionid: "sid" } : command;
    return { ok: true, json: () => reply };
  });
  globalThis.RTCPeerConnection = class {
    iceGatheringState = ice;
    dc = {};
    track = { kind: "audio", stop() { this.stopped = true; } };
    constructor() { peers.push(this); }
    addTransceiver(kind, options) { assert.deepEqual([kind, options], ["audio", { direction: "recvonly" }]); }
    createDataChannel(label, options) {
      assert.deepEqual([label, options], ["chat", { ordered: true }]);
      return this.dc;
    }
    createOffer() { return { type: "offer", sdp: "audio" }; }
    setLocalDescription(offer) { this.localDescription = offer; }
    setRemoteDescription() {
      this.ontrack({ track: this.track });
      this.dc.onopen();
    }
    emit(event) { this.dc.onmessage({ data: JSON.stringify({ type: "event", event }) }); }
    close() { this.closed = true; }
  };
  globalThis.Audio = class {
    async play() { assert.equal(this.muted, true); }
  };
  globalThis.MediaStream = class {
    constructor(tracks) { this.getTracks = () => tracks; }
  };
  t.after(() => { delete globalThis.RTCPeerConnection; delete globalThis.MediaStream; delete globalThis.Audio; });
  const audio = new AudioInput((status, error) => changes.push([status, error]));
  audio.context = {
    resume() {}, currentTime: 0, sampleRate: 48000, destination: "speakers",
    createMediaStreamSource(stream) {
      assert.deepEqual(stream.getTracks(), [peers.at(-1).track]);
      return {
        connect(analyser) { this.output = analyser; },
        disconnect() { this.output = null; },
      };
    },
    createAnalyser: () => ({
      connect: node => outputs.push(node),
      disconnect() { this.disconnected = true; },
      getFloatTimeDomainData: samples => samples.fill(0.2),
      getFloatFrequencyData: power => power.fill(-Infinity),
    }),
  };
  return { audio, requests, peers, outputs, changes };
}

test("only a published audio-only channel can start negotiation", async t => {
  const { audio, peers, changes } = lab(t, { config: {} });
  await audio.start("Channel audio", channel);
  assert.equal(peers.length, 0);
  assert.match(changes.at(-1)[1], /audio-only/);
});

test("Stop during a pending config request prevents an offer", async t => {
  let resolve;
  const config = new Promise(done => { resolve = done; });
  const { audio, peers, requests } = lab(t, { config });
  const starting = audio.start("Channel audio", channel);
  await setImmediate();
  audio.stop();
  resolve({ audio_only: true });
  await starting;
  assert.equal(requests.length, 1);
  assert.equal(peers.length, 0);
});

test("Stop while gathering ICE detaches the listener and never sends an offer", async t => {
  const { audio, peers, requests } = lab(t, { ice: "gathering" });
  const starting = audio.start("Channel audio", channel);
  await setImmediate();
  const [peer] = peers;
  assert.equal(typeof peer.onicegatheringstatechange, "function");
  audio.stop();
  assert.ok(peer.closed);
  assert.equal(peer.onicegatheringstatechange, null);
  await starting;
  assert.equal(requests.length, 1);
});

test("analysis runs between frames and advances only once per audio timestamp", async t => {
  const { audio } = lab(t);
  let tick, cleared;
  t.mock.method(globalThis, "setInterval", (fn, ms) => {
    assert.equal(ms, 8);
    tick = fn;
    return 17;
  });
  t.mock.method(globalThis, "clearInterval", id => { cleared = id; });
  await audio.start("Channel audio", channel);
  audio.context.currentTime = 0.008;
  tick();
  const pose = audio.weights;
  assert.ok(pose.closed < 0.75 && pose.closed > 0);
  audio.update(); // paint at the same audio timestamp
  assert.equal(audio.weights, pose);
  audio.current.analyser.getFloatTimeDomainData = samples => samples.fill(1).fill(0, -480);
  audio.context.currentTime = 0.016;
  tick();
  assert.equal(audio.rms, 0); // only the latest 10 ms at 48 kHz
  assert.ok(audio.weights.closed > pose.closed);
  audio.stop();
  assert.equal(cleared, 17);
});

test("interrupt gates buffered audio until the next reply, including rapid commands", async t => {
  const { audio, peers, outputs, requests } = lab(t);
  await audio.start("Channel audio", channel);
  const [peer] = peers;
  assert.deepEqual(outputs, ["speakers"]);
  audio.context.currentTime = 0.1;
  audio.update();
  assert.ok(audio.weights.closed < 0.1);
  const { receiver, source, analyser, controls: { speak, interrupt } } = audio.current;
  assert.ok(receiver.muted && receiver.srcObject);
  assert.equal(source.output, analyser);
  interrupt();
  assert.equal(audio.weights, rest);
  assert.equal(peer.track.enabled, false);
  assert.equal(source.output, null);
  speak("Hello");
  peer.emit("interrupted");
  peer.emit("agent_speech_start"); // old start before the second interrupt
  audio.context.currentTime = 0.2;
  audio.update();
  assert.equal(audio.weights, rest);
  await setImmediate();
  assert.deepEqual(requests, [
    ["/channel/test/config", undefined],
    ["/channel/offer", { ...channel, sdp: "audio", type: "offer" }],
    ["/interrupt_talk", { sessionid: "sid" }],
    ["/human", { sessionid: "sid", type: "echo", interrupt: true, text: "Hello" }],
  ]);
  peer.emit("interrupted");
  peer.emit("agent_speech_start");
  assert.equal(peer.track.enabled, true);
  assert.equal(source.output, analyser);
  audio.context.currentTime = 0.3;
  audio.update();
  assert.ok(audio.rms > 0);
  peer.emit("interrupted");
  audio.context.currentTime = 0.4;
  audio.update();
  assert.equal(audio.rms, 0);
  assert.equal(audio.weights, rest);
  audio.stop();
  assert.ok(peer.closed && peer.track.stopped);
  assert.equal(receiver.srcObject, null);
  assert.equal(source.output, null);
  assert.ok(analyser.disconnected);
});

test("a failed command releases both playback sinks and cancels queued commands", async t => {
  const { audio, peers, requests, changes } = lab(t, { command: { code: 1, msg: "session not found" } });
  await audio.start("Channel audio", channel);
  const { receiver, source, analyser, controls } = audio.current;
  controls.interrupt();
  controls.speak("Skipped");
  await setImmediate();
  assert.equal(requests.at(-1)[0], "/interrupt_talk");
  assert.deepEqual(changes.at(-1), ["Idle", "session not found"]);
  assert.ok(peers[0].closed && peers[0].track.stopped);
  assert.equal(receiver.srcObject, null);
  assert.equal(source.output, null);
  assert.ok(analyser.disconnected);
});

test("stopped connections cannot attach tracks or close a new session", async t => {
  const { audio, peers, outputs } = lab(t);
  await audio.start("Channel audio", channel);
  await audio.start("Channel audio", channel);
  const [old, current] = peers;
  old.ontrack({ track: old.track });
  old.emit("interrupted");
  old.dc.onclose();
  assert.equal(outputs.length, 2);
  assert.ok(old.closed && !current.closed && current.track.enabled);
  current.dc.onclose();
  assert.equal(audio.current, null);
});
