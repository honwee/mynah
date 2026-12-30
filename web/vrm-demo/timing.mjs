// Motion uses the render clock in seconds. Sample each event by its time slot
// so skipped frames and seeks never advance a random stream. Each slot has
// five independent draws for blink timing, glance timing, gaze X/Y and nod timing.
function random(seed, slot) {
  let x = seed + Math.imul(slot + 1, 0x9e3779b9);
  x = Math.imul(x ^ (x >>> 16), 0x21f0aaad);
  x = Math.imul(x ^ (x >>> 15), 0x735a2d97);
  return ((x ^ (x >>> 15)) >>> 0) / 2 ** 32;
}

function ease(x) {
  x = Math.max(0, Math.min(1, x));
  return x * x * (3 - 2 * x);
}

function pulse(age, rise, hold, fall) {
  return ease(age / rise) * ease((rise + hold + fall - age) / fall);
}

// A slower envelope than the mouth lets gestures span syllables and settle
// after Stop. Use the full elapsed time, even if physics takes a capped step.
export function speechLevel(previous, rms, dt) {
  const target = Math.max(0, Math.min(1, (rms - 0.01) / 0.11));
  const tau = target > previous ? 0.12 : 0.28;
  const level = target + (previous - target) * Math.exp(-dt / tau);
  return !target && level < 0.001 ? 0 : level;
}

const still = Object.freeze({
  breath: 0, pitch: 0, yaw: 0, roll: 0, torsoYaw: 0, torsoRoll: 0,
  blink: 0, gazeX: 0, gazeY: 0, leftArm: 0, rightArm: 0, happy: 0, relaxed: 0,
});

// Radians for rotations, signed unit breath and gaze, [0, 1] for expressions.
// The fixed default seed keeps the preview and offline recordings in sync.
export function motionAt(time, level = 0, { seed = 42, enabled = true } = {}) {
  if (!enabled) return still;
  const speech = Math.max(0, Math.min(1, level));
  const wave = (hz, phase = 0) => Math.sin(2 * Math.PI * hz * time + phase);

  // Jittering each start by up to 1.5 s gives 2–5 s between blinks.
  const blinkSlot = Math.floor(time / 3.5);
  const blinkAge = time - 3.5 * blinkSlot - 1.75 - 1.5 * random(seed, 5 * blinkSlot);
  const blink = pulse(blinkAge, 0.07, 0.04, 0.13);

  const glance = Math.floor(time / 3.1);
  const age = time - 3.1 * glance - 0.45 - 1.6 * random(seed, 5 * glance + 1);
  const look = pulse(age, 0.12, 0.3, 0.36);
  const gazeX = look * (2 * random(seed, 5 * glance + 2) - 1);
  const gazeY = look * (2 * random(seed, 5 * glance + 3) - 1);

  const beat = Math.floor(time / 2.3);
  const nodAge = time - 2.3 * beat - 0.2 - 1.4 * random(seed, 5 * beat + 4);
  const nod = 0.032 * speech * pulse(nodAge, 0.19, 0.02, 0.34);
  const gain = 1 + 0.3 * speech;
  return {
    breath: wave(0.24),
    pitch: gain * (0.019 * wave(0.17) + 0.009 * wave(0.37, 1.8)) + nod - 0.007 * gazeY,
    yaw: gain * (0.052 * wave(0.11) + 0.021 * wave(0.29, 1.3)) + 0.014 * gazeX,
    roll: gain * (0.032 * wave(0.14, 0.6) + 0.012 * wave(0.23, 2.1)),
    torsoYaw: 0.022 * wave(0.11, -0.9),
    torsoRoll: 0.015 * wave(0.14, -0.7) + 0.006 * wave(0.08, 1.1),
    blink, gazeX, gazeY,
    leftArm: speech * (0.022 + 0.016 * wave(0.43) + 0.006 * wave(0.71)),
    rightArm: speech * (0.022 + 0.016 * wave(0.38, 2.4) + 0.006 * wave(0.67, 1)),
    happy: (0.035 + 0.055 * speech) * (0.7 + 0.3 * wave(0.16)),
    relaxed: (0.08 - 0.04 * speech) * (0.7 + 0.3 * wave(0.09, 1.9)),
  };
}

function p95(values) {
  if (!values.length) return null;
  return values.slice().sort((a, b) => a - b)[Math.ceil(values.length * 0.95) - 1];
}

// Pulse times are on the Web Audio clock in ms. Frame intervals are measured
// separately with performance.now(), never subtracted from an audio timestamp.
export class DemoTiming {
  pulses = [];
  gaps = [];
  index = -1;

  constructor(start, period) {
    this.start = start;
    this.period = period;
  }

  reset(now) {
    this.pulses.length = this.gaps.length = 0;
    this.firstFrame = this.lastFrame = undefined;
    this.targetOpen = this.poseOpen = this.frameOpen = false;
    this.index = -1;
    this.start += Math.max(0, Math.ceil((now - this.start) / this.period)) * this.period;
  }

  analyse(now, wall, target, pose) {
    const index = Math.floor((now - this.start) / this.period);
    if (index < 0) return;
    // Include wholly skipped pulses, even after a background-tab stall.
    for (let i = Math.max(this.index + 1, index - 49); i <= index; i++) {
      this.pulses.push({ index: i, target: null, pose: null, submit: null });
      if (this.pulses.length > 50) this.pulses.shift();
    }
    this.index = index;
    const pulse = this.pulses.at(-1);
    const age = now - (this.start + index * this.period);
    if (target && !this.targetOpen) pulse.target ??= age;
    if (pose && !this.poseOpen && pulse.target !== null && pulse.pose === null) {
      pulse.pose = age;
      this.poseWall = wall;
    }
    this.targetOpen = target;
    this.poseOpen = pose;
  }

  submit(now, wall, open) {
    if (this.lastFrame) {
      this.gaps.push(wall - this.lastFrame.wall);
      if (this.gaps.length > 1800) this.gaps.shift();
    }
    this.lastFrame = { now, wall };
    this.firstFrame ??= this.lastFrame;
    const edge = open && !this.frameOpen;
    this.frameOpen = open;
    const pulse = this.pulses.at(-1);
    if (edge && pulse && pulse.pose !== null && pulse.submit === null) {
      pulse.submit = now - (this.start + pulse.index * this.period);
      pulse.waitWall = wall - this.poseWall;
      return true;
    }
    return false;
  }

  report() {
    const posed = this.pulses.filter(p => p.pose !== null);
    const submitted = posed.filter(p => p.submit !== null);
    return {
      p95Ms: {
        toTarget: p95(this.pulses.flatMap(p => p.target === null ? [] : [p.target])),
        smoothing: p95(posed.map(p => p.pose - p.target)),
        toPose: p95(posed.map(p => p.pose)),
        poseToSubmitWall: p95(submitted.map(p => p.waitWall)),
        toSubmit: p95(submitted.map(p => p.submit)),
        frameGap: p95(this.gaps),
      },
      frameIntervals: this.gaps.length,
      maxFrameGapMs: this.gaps.length ? Math.max(...this.gaps) : null,
      elapsedAudioMs: this.lastFrame ? this.lastFrame.now - this.firstFrame.now : 0,
      elapsedWallMs: this.lastFrame ? this.lastFrame.wall - this.firstFrame.wall : 0,
      submitted: submitted.length,
      missed: this.pulses.filter(p => p.index < this.index && p.submit === null).length,
      pulses: this.pulses.map(p => ({ ...p })),
    };
  }
}
