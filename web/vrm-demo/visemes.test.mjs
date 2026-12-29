import test from "node:test";
import assert from "node:assert/strict";
import { features, rest, smooth, visemes, vowels } from "./visemes.mjs";

function normalized(weights) {
  for (const v of [...vowels, "closed"]) assert.ok(weights[v] >= 0 && weights[v] <= 1);
  assert.ok(Math.abs(Object.values(weights).reduce((a, b) => a + b) - 1) < 1e-9);
}

test("silence and the noise floor close the mouth regardless of spectrum", () => {
  for (const rms of [0, 0.005, 0.01]) {
    assert.deepEqual(visemes({ rms, bands: [1, 1, 1, 1, 1, 1] }), rest);
  }
});

test("RMS controls opening, including a single peak and loud input", () => {
  const bands = [0, 0, 1, 0, 0, 0];
  const quiet = visemes({ rms: 0.025, bands });
  const loud = visemes({ rms: 1, bands });
  assert.ok(quiet.aa > 0 && quiet.aa < loud.aa);
  assert.equal(loud.aa, 1);
  normalized(quiet);
  normalized(loud);
});

const peaks = { aa: [750, 1250], ih: [250, 2500], ou: [250, 750], ee: [500, 2000], oh: [500, 1125] };
for (const [vowel, pair] of Object.entries(peaks)) {
  test(`paired peaks drive ${vowel} at different sample rates`, () => {
    for (const rate of [44100, 48000, 96000]) {
      const bins = new Float32Array(512).fill(-Infinity);
      for (const hz of pair) bins[Math.round(hz * 1024 / rate)] = -20;
      const input = features([0.25, -0.25], bins, rate);
      assert.equal(input.rms, 0.25);
      const weights = visemes(input);
      normalized(weights);
      assert.equal(weights[vowel], 1);
    }
  });
}

test("mixed vowels retain their proportions at different spectral gains", () => {
  const mix = scale => visemes({ rms: 0.08, bands: [0, 1, 4, 1, 0, 0].map(x => x * scale) });
  const w = mix(1);
  normalized(w);
  assert.ok(w.oh > 0 && w.aa === 2 * w.oh);
  assert.deepEqual(mix(0.25), w);
});

test("attack is faster than release and smoothing is independent of frame rate", () => {
  const open = { ...rest, aa: 1, closed: 0 };
  const first = smooth(rest, open, 16);
  assert.ok(first.aa > 1 - smooth(open, rest, 16).aa);
  assert.ok(first.aa < 1);
  assert.ok(Math.abs(smooth(first, open, 16).aa - smooth(rest, open, 32).aa) < 1e-9);
  assert.ok(smooth(rest, open, 100).aa > 0.95);
  assert.deepEqual(smooth(open, rest, 250), rest);
});

test("rapid vowel changes remain bounded and normalized", () => {
  let w = rest;
  for (let i = 0; i < 100; i++) {
    w = smooth(w, { ...rest, [vowels[i % vowels.length]]: 1, closed: 0 }, 17);
    normalized(w);
  }
});
