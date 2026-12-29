import test from "node:test";
import assert from "node:assert/strict";
import { DemoTiming } from "./timing.mjs";

test("scheduled onset, unsmoothed target, pose and frame use separate clocks", () => {
  const timing = new DemoTiming(100, 900);
  timing.submit(99, 5000, false);
  timing.analyse(110, 5012, true, false);
  timing.analyse(118, 5020, true, true);
  timing.analyse(126, 5028, true, true);
  assert.equal(timing.report().p95Ms.toSubmit, null);
  assert.ok(timing.submit(150, 5080, true));
  timing.submit(166, 5096, true);
  assert.deepEqual(timing.report().p95Ms, {
    toTarget: 10, smoothing: 8, toPose: 18, poseToSubmitWall: 60, toSubmit: 50, frameGap: 80,
  });
  assert.equal(timing.report().submitted, 1);
});

test("a skipped pulse or an unrendered pose counts as missed, not zero delay", () => {
  const timing = new DemoTiming(0, 900);
  timing.analyse(20, 20, true, true);
  timing.analyse(840, 840, false, false);
  timing.submit(841, 841, false);
  timing.analyse(1820, 1820, true, true);
  timing.submit(1821, 1821, true);
  assert.equal(timing.report().missed, 2);
  assert.equal(timing.report().p95Ms.toSubmit, 21);
  timing.analyse(2740, 2740, true, true); // still open across a stalled frame
  timing.submit(2750, 2750, true);
  assert.equal(timing.report().submitted, 1);
  timing.reset(2800);
  timing.analyse(3000, 3000, false, false);
  assert.equal(timing.report().pulses.length, 0);
});

test("nearest-rank P95 keeps only the last 50 scheduled pulses", () => {
  const timing = new DemoTiming(0, 900);
  for (let i = 0; i < 60; i++) {
    const at = i * 900 + i;
    timing.analyse(at, at, true, true);
    timing.submit(at, at, true);
    timing.analyse(at + 600, at + 600, false, false);
    timing.submit(at + 600, at + 600, false);
  }
  assert.equal(timing.report().p95Ms.toSubmit, 57);
  assert.equal(timing.report().submitted, 50);
  timing.analyse(1e9, 1e9, false, false);
  assert.equal(timing.report().missed, 49);
});
