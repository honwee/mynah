import { features, rest, smooth, visemes } from "./visemes.mjs";
import { connectChannel } from "./channel.mjs";
import { DemoTiming } from "./timing.mjs";

const interval = 0.9;
const peaks = [[750, 1250], [250, 2500], [250, 750], [500, 2000], [500, 1125]];

// Pulses with two spectral peaks and a quiet fundamental, separated by silence.
// The demo goes through the same analyser as files and the microphone.
function signal(context) {
  const rate = context.sampleRate;
  const buffer = context.createBuffer(1, Math.round(rate * interval * peaks.length), rate);
  const pcm = buffer.getChannelData(0);
  peaks.forEach(([a, b], index) => {
    const offset = Math.round(index * interval * rate);
    for (let i = 0; i < 0.55 * rate; i++) {
      const t = i / rate;
      const phase = 2 * Math.PI * t;
      const gain = 0.13 * Math.min(1, t / 0.025, (0.55 - t) / 0.12);
      pcm[offset + i] = gain * (Math.sin(a * phase) + 0.8 * Math.sin(b * phase) + 0.2 * Math.sin(125 * phase));
    }
  });
  return buffer;
}

export class AudioInput {
  weights = rest;
  rms = 0;
  samples = new Float32Array(1024);
  spectrum = new Float32Array(512);

  constructor(onChange) {
    this.onChange = onChange;
  }

  stop(error) {
    const current = this.current;
    this.current = null;
    clearInterval(current?.timer);
    current?.controller?.abort();
    if (current?.receiver) current.receiver.srcObject = null;
    current?.source?.disconnect();
    if (current?.playing) current.source.stop();
    current?.stream?.getTracks().forEach(track => track.stop());
    current?.analyser?.disconnect();
    this.clear();
    this.onChange("Idle", error);
  }

  clear() {
    this.samples.fill(0);
    this.weights = rest;
    this.rms = 0;
  }

  async start(kind, input) {
    this.stop();
    const current = this.current = {};
    const live = kind === "Channel audio";
    this.onChange(live ? "Connecting…" : "Starting…");
    try {
      const context = this.context ??= new AudioContext();
      await context.resume();
      if (this.current !== current) return;

      const analyser = current.analyser = context.createAnalyser();
      analyser.fftSize = this.samples.length;
      analyser.smoothingTimeConstant = 0;
      // Keep spectral resolution for the vowel pairs, but let the newest
      // 10 ms drive opening and closure. Analyse between paints as well as
      // immediately before rendering. Both callbacks use the audio clock.
      current.recent = this.samples.subarray(-Math.round(context.sampleRate * 0.01));
      const analyse = () => {
        current.last = context.currentTime;
        current.timer = setInterval(() => this.update(), 8);
      };
      if (live) {
        current.muted = false;
        current.controller = new AbortController();
        await connectChannel(input, current.controller.signal, {
          track: track => {
            current.track = track;
            track.enabled = !current.muted;
            current.stream = new MediaStream([track]);
            // Chromium 140 received RTP but decoded no samples for Web Audio
            // alone. Keep a muted sink alive to start the remote decoder.
            const receiver = current.receiver = new Audio();
            receiver.muted = true;
            receiver.srcObject = current.stream;
            receiver.play().catch(() => {
              if (this.current === current) this.stop("Could not start channel playback.");
            });
            current.source = context.createMediaStreamSource(current.stream);
            if (!current.muted) current.source.connect(analyser);
            analyser.connect(context.destination);
            analyse();
          },
          ready: controls => {
            current.controls = controls;
            this.onChange(kind);
          },
          mute: muted => {
            if (current.muted === muted) return;
            current.muted = muted;
            current.last = context.currentTime;
            if (current.track) {
              current.track.enabled = !muted;
              // The receiver can still have decoded samples buffered when
              // disabled. Cut the Web Audio path at the source as well.
              if (muted) current.source.disconnect();
              else current.source.connect(analyser);
            }
            if (muted) this.clear();
          },
          fail: error => this.stop(error),
        });
        return;
      }

      const ended = () => {
        if (this.current === current) this.stop();
      };
      if (kind === "Microphone") {
        const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
        // Stop may have been pressed while the browser's permission prompt was open.
        if (this.current !== current) return stream.getTracks().forEach(track => track.stop());
        current.stream = stream;
        stream.getAudioTracks()[0].onended = ended;
        current.source = context.createMediaStreamSource(stream);
      } else {
        const buffer = input ? await context.decodeAudioData(await input.arrayBuffer()) : signal(context);
        if (this.current !== current) return;
        current.source = context.createBufferSource();
        current.source.buffer = buffer;
        current.source.loop = !input;
        current.source.onended = ended;
      }

      current.source.connect(analyser);
      analyse();
      if (!current.stream) {
        // Never monitor the microphone through the speakers.
        analyser.connect(context.destination);
        const start = context.currentTime + 0.05;
        current.source.start(start);
        current.playing = true;
        if (!input) current.timing = new DemoTiming(start * 1000, interval * 1000);
      }
      this.onChange(kind);
    } catch (error) {
      if (this.current !== current) return;
      if (live) return this.stop(error.message);
      this.stop(kind === "Microphone"
        ? "Microphone unavailable. Check permissions and use localhost or HTTPS."
        : "Could not play audio. Check the file format and browser audio settings.");
    }
  }

  update() {
    const current = this.current;
    if (!current?.source || current.muted) return;
    const now = this.context.currentTime;
    const elapsedMs = 1000 * (now - current.last);
    if (elapsedMs <= 0) return; // don't smooth twice over the same audio
    current.last = now;
    const { analyser, recent, timing } = current;
    analyser.getFloatTimeDomainData(this.samples);
    analyser.getFloatFrequencyData(this.spectrum);
    const input = features(recent, this.spectrum, this.context.sampleRate);
    this.rms = input.rms;
    const target = visemes(input);
    this.weights = smooth(this.weights, target, elapsedMs);
    timing?.analyse(1000 * this.context.currentTime, performance.now(), target.closed <= 0.75, this.weights.closed <= 0.75);
  }
}
