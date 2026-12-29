import test from "node:test";
import assert from "node:assert/strict";
import { features, rest, smooth, visemes } from "./visemes.mjs";

// Formant-like pairs with a weaker fundamental. All fixtures are generated
// PCM, including the changing envelope within a window during a glide.
const pairs = { a: [760, 1330], o: [490, 990], e: [510, 1430], i: [290, 2600], u: [310, 730], ü: [310, 2010] };
const targets = { a: "aa", o: "oh", e: "ee", i: "ih", u: "ou" };
const tone = (hz, t) => Math.sin(2 * Math.PI * hz * t);
function vowel(name, t) {
  const [f1, f2] = pairs[name];
  return 0.16 * tone(f1, t) + 0.12 * tone(f2, t) + 0.02 * tone(140, t);
}

// Approximate an unsmoothed AnalyserNode using a Blackman window and the
// Goertzel recurrence for each DFT bin in the analysed range.
function analyse(signal, endMs = 80, rate = 48000) {
  const n = 1024;
  const pcm = Float32Array.from({ length: n }, (_, i) => signal(endMs / 1000 + (i - n) / rate));
  const window = pcm.map((x, i) => {
    const a = 2 * Math.PI * i / n;
    return x * (0.42 - 0.5 * Math.cos(a) + 0.08 * Math.cos(2 * a));
  });
  const bins = new Float32Array(n / 2).fill(-Infinity);
  for (let k = 1; k * rate / n < 7500; k++) {
    const c = 2 * Math.cos(2 * Math.PI * k / n);
    let a = 0, b = 0;
    for (let i = 0; i < n; i++) {
      const next = window[i] + c * a - b;
      b = a;
      a = next;
    }
    bins[k] = 10 * Math.log10((a * a + b * b - c * a * b) / (n * n));
  }
  return features(pcm.subarray(-Math.round(rate * 0.01)), bins, rate);
}

test("demo pulse targets still dominate with window leakage", () => {
  const peaks = { aa: [750, 1250], ih: [250, 2500], ou: [250, 750], ee: [500, 2000], oh: [500, 1125] };
  for (const rate of [44100, 48000, 96000]) {
    for (const [name, [a, b]] of Object.entries(peaks)) {
      const pulse = t => 0.13 * (tone(a, t) + 0.8 * tone(b, t) + 0.2 * tone(125, t));
      const w = visemes(analyse(pulse, 80, rate));
      assert.equal(w[name], Math.max(...Object.values(w)));
    }
  }
});

test("Mandarin a/o/e/i/u and front rounded ü use all five VRM targets", () => {
  for (const rate of [44100, 48000, 96000]) {
    for (const name of Object.keys(pairs)) {
      const w = visemes(analyse(t => vowel(name, t), 80, rate));
      if (name === "ü") {
        assert.ok(w.ou > 0.5 && w.ih > 0.25 && w.ou + w.ih > 0.8);
      } else {
        assert.ok(w[targets[name]] > 0.6, `${name} at ${rate} Hz`);
      }
    }
  }
});

for (const final of ["ai", "ei", "ao", "ou"]) {
  test(`Mandarin ${final} glides between targets without a closure`, () => {
    const [from, to] = final;
    const glide = t => {
      const mix = Math.max(0, Math.min(1, (t - 0.08) / 0.096));
      return (1 - mix) * vowel(from, t) + mix * vowel(to, t);
    };
    let w = rest;
    for (let ms = 8; ms <= 256; ms += 8) {
      w = smooth(w, visemes(analyse(glide, ms)), 8);
      if (ms >= 80) assert.ok(w.closed < 0.2);
      if (ms === 80) assert.ok(w[targets[from]] > 0.6);
      if (ms === 160) assert.ok(w[targets[from]] > 0.1 && w[targets[to]] > 0.1);
    }
    assert.ok(w[targets[to]] > 0.6);
  });
}

test("b/p gap, m-like murmur and f-like friction close, then a vowel reopens", () => {
  const open = visemes(analyse(t => vowel("a", t)));
  for (const signal of [
    () => 0,
    t => 0.05 * tone(180, t) + 0.01 * tone(300, t),
    t => 0.03 * (tone(4200, t) + tone(5370, t) + tone(6100, t)),
  ]) {
    const target = visemes(analyse(signal));
    assert.deepEqual(target, rest);
    const shut = smooth(open, target, 64);
    assert.ok(shut.closed > 0.9);
    assert.ok(smooth(shut, open, 8).closed < 0.75);
  }
  assert.ok(visemes(analyse(t => 0.3 * vowel("u", t))).ou > 0.4);
});
