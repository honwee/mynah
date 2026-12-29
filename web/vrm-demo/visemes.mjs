// Input is the same linear PCM and dB spectrum as Web Audio's AnalyserNode.
export const vowels = ["aa", "ih", "ou", "ee", "oh"];
export const rest = Object.freeze({ aa: 0, ih: 0, ou: 0, ee: 0, oh: 0, closed: 1 });

const edges = [100, 400, 625, 950, 1550, 2250, 3500];

export function features(samples, spectrum, sampleRate) {
  let sum = 0;
  for (const x of samples) sum += x * x;
  const hz = sampleRate / (2 * spectrum.length);
  const bands = [];
  for (let b = 0; b < edges.length - 1; b++) {
    let power = 0;
    for (let i = Math.ceil(edges[b] / hz); i < spectrum.length && i * hz < edges[b + 1]; i++) {
      power += 10 ** (spectrum[i] / 10);
    }
    bands.push(power);
  }
  return { rms: Math.sqrt(sum / samples.length), bands };
}

export function visemes({ rms, bands }) {
  // Gate background noise, then compress the range between quiet and loud speech.
  if (rms <= 0.01) return rest;
  const open = Math.min(1, Math.sqrt((rms - 0.01) / 0.11));
  // Coarse first/second formant pairs. A single peak still opens the jaw.
  const [low, mid, high, back, front, bright] = bands;
  const scores = {
    aa: Math.sqrt(high * back),
    ih: Math.sqrt(low * bright),
    ou: Math.sqrt(low * high),
    ee: Math.sqrt(mid * front),
    oh: Math.sqrt(mid * back),
  };
  const sum = Object.values(scores).reduce((a, b) => a + b);
  if (!sum) return { ...rest, aa: open, closed: 1 - open };
  for (const v of vowels) scores[v] *= open / sum;
  return { ...scores, closed: 1 - open };
}

export function smooth(previous, target, elapsedMs) {
  // One interpolation factor keeps the six weights normalized across vowel changes.
  const tau = target.closed < previous.closed ? 32 : 45;
  const mix = 1 - Math.exp(-elapsedMs / tau);
  const next = {};
  for (const key of Object.keys(rest)) {
    next[key] = previous[key] + mix * (target[key] - previous[key]);
  }
  return target.closed === 1 && next.closed > 0.99 ? rest : next;
}
