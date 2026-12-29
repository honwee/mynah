import test from "node:test";
import assert from "node:assert/strict";
import { setImmediate } from "node:timers/promises";
import { Mynah } from "./src/mynah.js";

function mockGlobal(t, name, value) {
  const original = Object.getOwnPropertyDescriptor(globalThis, name);
  Object.defineProperty(globalThis, name, { configurable: true, value });
  t.after(() => {
    if (original) Object.defineProperty(globalThis, name, original);
    else delete globalThis[name];
  });
}

function microphone() {
  const tracks = [0, 1].map(() => ({ stops: 0, stop() { this.stops++; } }));
  return { getTracks: () => tracks, getAudioTracks: () => tracks };
}

function lab(t, options) {
  const peers = [], streams = [], errors = [], connected = [], disconnected = [];
  const mediaDevices = {
    async getUserMedia() {
      const stream = microphone();
      streams.push(stream);
      return stream;
    },
  };
  mockGlobal(t, "navigator", { mediaDevices });
  class Peer {
    iceGatheringState = "complete";
    dc = { readyState: "open", send: t.mock.fn() };
    transceivers = [];
    tracks = [];
    closes = 0;
    constructor() { peers.push(this); }
    createDataChannel() { return this.dc; }
    addTransceiver(kind, { direction }) { this.transceivers.push([kind, direction]); }
    addTrack(track) { this.tracks.push(track); }
    async createOffer() { return { type: "offer", sdp: "outgoing" }; }
    async setLocalDescription(offer) { this.localDescription = offer; }
    async setRemoteDescription(answer) { this.remoteDescription = answer; }
    state(value) {
      this.connectionState = value;
      this.onconnectionstatechange?.();
    }
    close() {
      if (++this.closes === 1) this.state("closed");
    }
  }
  mockGlobal(t, "RTCPeerConnection", Peer);
  const answer = { sdp: "incoming" };
  const request = t.mock.method(globalThis, "fetch", async path => {
    const data = path.endsWith("/config") ? { bg_image: "new" } :
      { ...answer, sessionid: "session-" + peers.length };
    return { ok: true, json: async () => data };
  });
  const client = new Mynah(options);
  client.on("error", e => errors.push(e));
  client.on("connected", e => connected.push(e));
  client.on("disconnected", e => disconnected.push(e));
  return { client, Peer, peers, streams, mediaDevices, answer, request, errors, connected, disconnected };
}

function assertReleased({ client, peers, streams, disconnected }) {
  assert.equal(peers[0].closes, 1);
  for (const track of streams[0].getTracks()) assert.equal(track.stops, 1);
  assert.equal(client.sessionId, null);
  assert.equal(client.micOn, false);
  assert.equal(client.mic(true), false);
  assert.equal(disconnected.length, 1);
}

for (const slug of ["", "demo"]) {
  const offer = slug ? "/channel/offer" : "/offer";
  test(offer + " session token is private and scoped to control requests for that connection", async t => {
    const { client, peers, answer, request, connected } = lab(t, { slug, token: "channel-key" });
    answer.session_token = "session-key";
    await client.connect();
    const [peer] = peers;
    peer.state("connected");
    peer.dc.onopen();
    assert.deepEqual(connected, [{ mic: true, sessionId: "session-1" }]);
    assert.deepEqual(peer.remoteDescription, { type: "answer", sdp: "incoming" });
    assert.deepEqual(peer.dc.send.mock.calls[0].arguments, [JSON.stringify({ type: "abilities", abilities: [] })]);
    assert.ok(!JSON.stringify(client).includes(answer.session_token));

    const [url, options] = request.mock.calls.at(-1).arguments;
    assert.equal(url, offer);
    assert.deepEqual(JSON.parse(options.body), {
      sdp: "outgoing", type: "offer", ...(slug && { slug, token: "channel-key" }),
    });
    const controls = async session => {
      const before = request.mock.callCount();
      await client.ask("question");
      await client.say("answer");
      await client.interrupt();
      const calls = request.mock.calls.slice(before).map(({ arguments: [path, init] }) => [
        path, JSON.parse(init.body),
      ]);
      assert.deepEqual(calls, [
        ["/human", { text: "question", type: "chat", interrupt: true, ...session }],
        ["/human", { text: "answer", type: "echo", interrupt: true, ...session }],
        ["/interrupt_talk", session],
      ]);
    };
    await controls({ sessionid: "session-1", session_token: "session-key" });
    client.disconnect();
    const before = request.mock.callCount();
    await client.interrupt();
    assert.equal(request.mock.callCount(), before);

    delete answer.session_token;
    await client.connect();
    await controls({ sessionid: "session-2" });
    client.disconnect();
  });
}

test("clients keep independent tokens and a rejected control is not retried", async t => {
  const { client, answer, request, errors } = lab(t);
  const other = new Mynah();
  answer.session_token = "first-key";
  await client.connect();
  answer.session_token = "second-key";
  await other.connect();
  const denied = { ok: false, status: 401 };
  request.mock.mockImplementationOnce(async () => denied);
  assert.equal(await client.interrupt(), denied);
  client.disconnect();
  await other.interrupt();
  assert.deepEqual(request.mock.calls.slice(2).map(call => JSON.parse(call.arguments[1].body)), [
    { sessionid: "session-1", session_token: "first-key" },
    { sessionid: "session-2", session_token: "second-key" },
  ]);
  assert.deepEqual(errors, []);
  other.disconnect();
});

test("malformed offers cannot include credentials in errors or enable controls", async t => {
  const fixture = lab(t);
  const { client, request, errors } = fixture;
  const invalid = new SyntaxError('Unexpected token in "session_token":"private"');
  request.mock.mockImplementationOnce(async () => ({ ok: true, json: async () => { throw invalid; } }));
  await assert.rejects(client.connect(), { message: "无法解析连接应答" });
  assertReleased(fixture);
  assert.equal(errors[0].message, "无法解析连接应答");
  assert.notEqual(errors[0].cause, invalid);
  request.mock.mockImplementationOnce(async () => ({ ok: true, json: async () => ({ session_token: "private" }) }));
  await assert.rejects(client.connect(), { message: "连接应答缺少会话 ID" });
  await client.interrupt();
  assert.equal(request.mock.callCount(), 2);
  assert.doesNotMatch(JSON.stringify(errors), /private/);
  await client.connect();
  assert.equal(client.sessionId, "session-3");
  client.disconnect();
});

for (const step of ["addTrack", "createOffer", "setLocalDescription", "fetch", "setRemoteDescription"]) {
  test(step + " failure releases the attempt and allows retry", async t => {
    const fixture = lab(t);
    const { client, Peer, peers, request, errors, streams, answer } = fixture;
    answer.session_token = "failed-session-key";
    const failure = new Error(step);
    const fail = async () => { throw failure; };
    if (step === "addTrack") t.mock.method(Peer.prototype, step, () => { throw failure; }, { times: 1 });
    else if (step === "fetch") request.mock.mockImplementationOnce(fail);
    else t.mock.method(Peer.prototype, step, fail, { times: 1 });

    await assert.rejects(client.connect(), e => e === failure);
    assertReleased(fixture);
    assert.deepEqual(errors, [{ kind: "connect", message: failure.message, cause: failure }]);

    delete answer.session_token;
    assert.equal(await client.connect(), client);
    assert.equal(client.sessionId, "session-2");
    assert.equal(client.micOn, true);
    assert.deepEqual(peers[1].tracks, streams[1].getTracks());
    assert.deepEqual(peers[1].remoteDescription, { type: "answer", sdp: "incoming" });
    await client.interrupt();
    assert.deepEqual(JSON.parse(request.mock.calls.at(-1).arguments[1].body), { sessionid: "session-2" });
    client.disconnect();
  });
}

test("HTTP failure retains offer metadata and emits each event once", async t => {
  const fixture = lab(t);
  const { client, request, errors, peers } = fixture;
  request.mock.mockImplementationOnce(async () => ({ ok: false, status: 401 }));
  const title = "需要访问令牌", message = "此频道受令牌保护，请使用包含密钥的完整分享链接。";
  await assert.rejects(client.connect(), { status: 401, title, message });
  assertReleased(fixture);
  client.disconnect();
  assertReleased(fixture);
  assert.deepEqual(errors, [{ kind: "offer", status: 401, title, message }]);
  await client.connect();
  assert.equal(peers[1].closes, 0);
  assert.equal(client.sessionId, "session-2");
  client.disconnect();
});

test("microphone denial reports a warning and connects with receive-only audio", async t => {
  const { client, mediaDevices, peers, errors, connected, disconnected } = lab(t);
  const denied = new Error("permission denied");
  mediaDevices.getUserMedia = async () => { throw denied; };
  await client.connect();
  peers[0].state("connected");
  assert.equal(errors.length, 1);
  assert.equal(errors[0].kind, "mic");
  assert.equal(errors[0].cause, denied);
  assert.deepEqual(peers[0].transceivers, [["video", "recvonly"], ["audio", "recvonly"]]);
  assert.deepEqual(connected, [{ mic: false, sessionId: "session-1" }]);
  assert.equal(disconnected.length, 0);
  client.disconnect();
});

test("disconnect during config prevents a stale peer or config update", async t => {
  const { client, request, peers } = lab(t, { slug: "demo" });
  let resolve;
  const config = new Promise(done => { resolve = done; });
  request.mock.mockImplementationOnce(async () => ({ ok: true, json: () => config }));
  const first = client.connect();
  await setImmediate();
  client.disconnect();
  await client.connect();
  resolve({ bg_image: "old" });
  await first;
  assert.equal(peers.length, 1);
  assert.equal(client.cfg.bg_image, "new");
  client.disconnect();
});

test("a late microphone grant releases only the abandoned tracks", async t => {
  const { client, mediaDevices, peers, streams, errors, disconnected, request } = lab(t);
  let grant;
  t.mock.method(mediaDevices, "getUserMedia", () => new Promise(done => { grant = done; }), { times: 1 });
  const first = client.connect();
  client.disconnect();
  await client.connect();
  const late = microphone();
  grant(late);
  await first;
  for (const track of late.getTracks()) assert.equal(track.stops, 1);
  assert.equal(peers[0].closes, 1);
  assert.equal(peers[1].closes, 0);
  assert.equal(request.mock.callCount(), 1);
  assert.equal(client.sessionId, "session-2");
  assert.equal(client.micOn, true);
  client.mic(false);
  for (const track of streams[0].getTracks()) assert.equal(track.enabled, false);
  assert.equal(errors.length, 0);
  assert.equal(disconnected.length, 1);
  client.disconnect();
});

test("disconnect during ICE gathering releases resources without posting an offer", async t => {
  const fixture = lab(t);
  const { client, peers, request, errors } = fixture;
  const first = client.connect();
  peers[0].iceGatheringState = "gathering";
  await setImmediate();
  assert.equal(typeof peers[0].onicegatheringstatechange, "function");
  client.disconnect();
  await first;
  assert.equal(peers[0].onicegatheringstatechange, null);
  assert.equal(request.mock.callCount(), 0);
  assert.equal(errors.length, 0);
  assertReleased(fixture);
});

test("a late answer and queued peer and data channel callbacks cannot affect a retry", async t => {
  const { client, request, peers, errors, connected, disconnected } = lab(t);
  const subtitles = [];
  client.on("subtitle", e => subtitles.push(e));
  client._video = { srcObject: null };
  let resolve;
  const answer = new Promise(done => { resolve = done; });
  request.mock.mockImplementationOnce(async () => ({ ok: true, json: () => answer }));
  const first = client.connect();
  await setImmediate();
  const [old] = peers;
  const { ontrack, onconnectionstatechange } = old;
  const { onopen, onmessage } = old.dc;
  client.disconnect();
  await client.connect();
  const current = peers[1];
  const stream = {};
  current.ontrack({ streams: [stream] });
  resolve({ sessionid: "stale", session_token: "stale-key", sdp: "old" });
  await first;
  ontrack({ streams: [{}] });
  onopen();
  onmessage({ data: JSON.stringify({ status: "ing", text: "stale" }) });
  old.connectionState = "connected";
  onconnectionstatechange();
  old.connectionState = "failed";
  onconnectionstatechange();
  assert.equal(old.remoteDescription, undefined);
  assert.equal(client.sessionId, "session-2");
  await client.interrupt();
  assert.deepEqual(JSON.parse(request.mock.calls.at(-1).arguments[1].body), { sessionid: "session-2" });
  assert.equal(client._video.srcObject, stream);
  assert.equal(current.dc.send.mock.callCount(), 0);
  assert.equal(current.closes, 0);
  assert.equal(subtitles.length, 0);
  assert.equal(connected.length, 0);
  assert.equal(errors.length, 0);
  assert.equal(disconnected.length, 1);
  current.state("failed");
  assert.equal(current.closes, 1);
  assert.equal(disconnected.length, 2);
});

test("a late rejection reaches its caller without tearing down the new connection", async t => {
  const fixture = lab(t);
  const { client, Peer, peers, errors, disconnected } = fixture;
  let reject;
  const pending = new Promise((_, fail) => { reject = fail; });
  t.mock.method(Peer.prototype, "setRemoteDescription", () => pending, { times: 1 });
  const first = client.connect();
  await setImmediate();
  client.disconnect();
  assertReleased(fixture);
  await client.connect();
  const failure = new Error("old answer rejected");
  reject(failure);
  await assert.rejects(first, e => e === failure);
  assert.equal(client.sessionId, "session-2");
  assert.equal(peers[1].closes, 0);
  assert.equal(errors.length, 0);
  assert.equal(disconnected.length, 1);
  client.disconnect();
});
