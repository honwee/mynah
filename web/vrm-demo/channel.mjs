// The lab receives replies only. Local microphone testing never adds a sender.
export async function connectChannel({ slug, token }, signal, { track, ready, mute, fail }) {
  async function request(path, body) {
    const response = await fetch(path, body ? {
      signal, method: "POST", headers: { "Content-Type": "application/json" },
      body: JSON.stringify(body),
    } : { signal });
    if (!response.ok) throw new Error(`Channel request failed (HTTP ${response.status}).`);
    try { return await response.json(); }
    catch { throw new Error("Invalid channel response."); }
  }

  const config = await request(`/channel/${encodeURIComponent(slug)}/config`);
  if (signal.aborted) return;
  if (config.audio_only !== true) throw new Error("Choose a published audio-only channel.");

  const pc = new RTCPeerConnection({ iceServers: [] });
  let session;
  signal.addEventListener("abort", () => {
    session = null;
    pc.close();
  }, { once: true });
  const dc = pc.createDataChannel("chat", { ordered: true });
  pc.addTransceiver("audio", { direction: "recvonly" });
  const disconnected = () => {
    if (!signal.aborted) fail("Channel disconnected.");
  };
  dc.onclose = dc.onerror = disconnected;
  pc.onconnectionstatechange = () => {
    if (["failed", "closed", "disconnected"].includes(pc.connectionState)) disconnected();
  };
  pc.ontrack = ({ track: remote }) => {
    if (signal.aborted || remote.kind !== "audio") return;
    remote.onended = disconnected;
    try { track(remote); } catch { fail("Could not play channel audio."); }
  };

  // No trickle ICE on /channel/offer. Use the visitor's two-second bound.
  await pc.setLocalDescription(await pc.createOffer());
  if (!signal.aborted && pc.iceGatheringState !== "complete") {
    await new Promise(resolve => {
      function finish() {
        clearTimeout(timeout);
        signal.removeEventListener("abort", finish);
        pc.onicegatheringstatechange = null;
        resolve();
      }
      const timeout = setTimeout(finish, 2000);
      signal.addEventListener("abort", finish);
      pc.onicegatheringstatechange = () => {
        if (pc.iceGatheringState === "complete") finish();
      };
    });
  }
  if (signal.aborted) return;
  const { type, sdp } = pc.localDescription;
  const answer = await request("/channel/offer", { type, sdp, slug, token });
  if (signal.aborted) return;
  if (!answer?.sessionid) throw new Error("Missing session ID.");
  session = { sessionid: answer.sessionid };
  if (typeof answer.session_token === "string" && answer.session_token) {
    session.session_token = answer.session_token;
  }

  // Both commands call Session.Interrupt. Wait for each ordered interruption
  // before accepting a speech start, even if a canceled start is in flight.
  let pending = Promise.resolve();
  let interrupts = 0;
  function send(path, fields) {
    if (signal.aborted) return;
    mute(true);
    interrupts++;
    pending = pending.then(async () => {
      if (signal.aborted) return;
      const result = await request(path, { ...session, ...fields });
      if (signal.aborted) return;
      if (result.code !== 0) {
        // A server error may echo the command body. Keep authenticated errors generic.
        throw new Error((!session.session_token && result.msg) || "Channel command failed.");
      }
    }).catch(error => {
      if (!signal.aborted) fail(error.message);
    });
  }
  dc.onopen = () => {
    if (signal.aborted) return;
    ready({
      speak: text => send("/human", { text, type: "echo", interrupt: true }),
      interrupt: () => send("/interrupt_talk"),
    });
  };
  dc.onmessage = ({ data }) => {
    if (signal.aborted) return;
    let message;
    try { message = JSON.parse(data); } catch { return; }
    if (message?.type !== "event") return;
    if (message.event === "interrupted") {
      if (interrupts) interrupts--;
      mute(true);
    }
    if (message.event === "agent_speech_start" && !interrupts) mute(false);
  };
  await pc.setRemoteDescription({ type: "answer", sdp: answer.sdp });
}
