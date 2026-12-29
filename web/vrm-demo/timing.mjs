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
