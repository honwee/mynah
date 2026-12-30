import test from "node:test";
import assert from "node:assert/strict";
import { motionAt, speechLevel } from "./timing.mjs";

test("seeded motion is repeatable across seeks and 30/60 fps sampling", () => {
  const sample = (frame, fps, seed = 17) => motionAt(frame / fps, 0.6, { seed });
  const frames = Array.from({ length: 600 }, (_, i) => sample(i, 30));
  let blinkChanged = false, gazeChanged = false;
  for (let i = 1199; i >= 0; i--) {
    const pose = sample(i, 60);
    if (i % 2) continue;
    assert.deepEqual(pose, frames[i / 2]);
    const other = sample(i, 60, 18);
    blinkChanged ||= pose.blink !== other.blink;
    gazeChanged ||= pose.gazeX !== other.gazeX;
  }
  assert.ok(blinkChanged && gazeChanged);
});

test("motion stays within conservative bounds even for loud input", () => {
  const limits = {
    breath: 1, pitch: 0.076, yaw: 0.11, roll: 0.058, torsoYaw: 0.022, torsoRoll: 0.021,
    gazeX: 1, gazeY: 1, blink: 1, leftArm: 0.044, rightArm: 0.044, happy: 0.09, relaxed: 0.08,
  };
  for (let i = 0; i < 3600; i++) {
    const pose = motionAt(i / 30, i % 2 ? 2 : -1);
    for (const [key, limit] of Object.entries(limits)) {
      assert.ok(Math.abs(pose[key]) <= limit, key);
    }
    for (const key of ["blink", "happy", "relaxed", "leftArm", "rightArm"]) {
      assert.ok(pose[key] >= 0, key);
    }
  }
});

test("breathing cycles at 0.24 Hz while the torso and head sway out of phase", () => {
  const period = 1 / 0.24;
  assert.equal(motionAt(0).breath, 0);
  assert.ok(motionAt(period / 4).breath > 0.99);
  assert.ok(motionAt(3 * period / 4).breath < -0.99);
  assert.ok(Math.abs(motionAt(1).breath - motionAt(period + 1, 1).breath) < 1e-9);
  const { torsoRoll, roll, torsoYaw, yaw } = motionAt(0);
  assert.ok(torsoRoll * roll < 0 && torsoYaw * yaw < 0);
});

test("blinks vary by 2–5 seconds, close quickly, hold shut and ease open at 30 fps", () => {
  const starts = [];
  let curve = [];
  for (let i = 0; i < 90 * 30; i++) {
    const { blink } = motionAt(i / 30);
    if (blink > 0) {
      if (!curve.length) starts.push(i);
      curve.push(blink);
    } else if (curve.length) {
      const shut = curve.indexOf(1);
      const opening = curve.lastIndexOf(1) + 1;
      assert.ok(shut >= 1 && shut < curve.length - opening);
      assert.ok(curve.every((x, j) => !j || (j <= shut ? x >= curve[j - 1] : x <= curve[j - 1])));
      assert.ok(curve.length >= 7 && curve.length <= 8);
      curve = [];
    }
  }
  const gaps = starts.slice(1).map((start, i) => (start - starts[i]) / 30);
  assert.ok(gaps.length >= 20 && new Set(gaps).size > 5);
  assert.ok(gaps.every(seconds => seconds >= 2 && seconds <= 5));
});

test("glances go both ways and return to center", () => {
  const gaze = Array.from({ length: 30 * 30 }, (_, i) => motionAt(i / 30));
  for (const key of ["gazeX", "gazeY"]) {
    assert.ok(gaze.some(p => p[key] > 0.3) && gaze.some(p => p[key] < -0.3));
  }
  let away = 0;
  for (const { gazeX, gazeY } of gaze) {
    away = gazeX || gazeY ? away + 1 : 0;
    assert.ok(away <= 24);
  }
});

test("speech increases head motion, adds nods and gestures, and shifts expression", () => {
  let idlePower = 0, speakingPower = 0, nods = 0;
  for (let i = 0; i < 600; i++) {
    const idle = motionAt(i / 30), speaking = motionAt(i / 30, 1);
    idlePower += idle.yaw ** 2 + idle.roll ** 2;
    speakingPower += speaking.yaw ** 2 + speaking.roll ** 2;
    if (speaking.pitch - idle.pitch > 0.02) nods++;
    assert.ok(speaking.happy > idle.happy && speaking.relaxed < idle.relaxed);
    assert.equal(idle.leftArm, 0);
    assert.equal(idle.rightArm, 0);
    assert.ok(speaking.leftArm + speaking.rightArm > 0);
    assert.equal(speaking.blink, idle.blink);
  }
  assert.ok(speakingPower > 1.4 * idlePower && nods > 0 && nods < 150);
});

test("RMS envelope depends on elapsed seconds and settles exactly at rest", () => {
  assert.equal(speechLevel(0, 0.01, 1), 0);
  function hold(fps) {
    let level = 0;
    for (let i = 0; i < fps; i++) level = speechLevel(level, 0.2, 1 / fps);
    return level;
  }
  const loud = hold(30);
  assert.ok(loud > 0.99 && Math.abs(hold(60) - loud) < 1e-9);
  assert.ok(speechLevel(loud, 0, 0.1) > 0.5);
  assert.equal(speechLevel(loud, 0, 2), 0);
});

test("motion off zeros every channel even during speech and blinking", () => {
  const off = motionAt(2, 1, { enabled: false });
  assert.deepEqual(Object.keys(off).sort(), Object.keys(motionAt(2, 1)).sort());
  assert.ok(Object.values(off).every(value => value === 0));
});
