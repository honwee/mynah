// Input is the same linear PCM and dB spectrum as Web Audio's AnalyserNode.
export const vowels = ["aa", "ih", "ou", "ee", "oh"];
export const rest = Object.freeze({ aa: 0, ih: 0, ou: 0, ee: 0, oh: 0, closed: 1 });

// Keep the second peak of rounded o below the central vowel in Mandarin e.
// The extra high band catches frication outside the vowel bands.
const edges = [100, 400, 625, 875, 1200, 2250, 3500, 7500];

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
  if (rms <= 0.01) return rest;
  const [low, mid, high, back, front, bright, hiss = 0] = bands;
  // Silence covers the stop gap in b/p. A quiet low murmur (m) or mostly
  // high-frequency friction (f) also suggests closure. These cues aren't
  // unique to the initials. Keep vowels with a clear second peak open.
  const other = mid + high + back + front + bright;
  if (rms < 0.06 && (low > 9 * (other + hiss) || hiss > 4 * (low + other))) return rest;

  const open = Math.min(1, Math.sqrt((rms - 0.01) / 0.11));
  // Coarse first/second formant pairs. VRM has no dedicated ü preset.
  // Blend the rounding of ou with the front articulation of ih.
  const roundedFront = Math.sqrt(low * front);
  const scores = {
    aa: Math.sqrt(high * (back + front)),
    ih: Math.sqrt(low * bright) + 0.35 * roundedFront,
    ou: Math.sqrt(low * (high + back)) + 0.65 * roundedFront,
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
  const tau = target.closed < previous.closed ? 18 : 24;
  const mix = 1 - Math.exp(-elapsedMs / tau);
  const next = {};
  for (const key of Object.keys(rest)) {
    next[key] = previous[key] + mix * (target[key] - previous[key]);
  }
  return target.closed === 1 && next.closed > 0.99 ? rest : next;
}
