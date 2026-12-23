// Synthesizes the soundtrack of one walkthrough from the scene's own timeline: a quiet plucked bed
// at 100 BPM plus a small sound for every shutter, message, click and approval. No samples.

import { writeFileSync } from "node:fs";

const SR = 44100;
export const BEAT = 0.6;
const KEY = { developers: 0, sales: 2, shops: 5, support: -3, agencies: 3 };

export function soundtrack(meta, file) {
  const N = Math.ceil(meta.duration * SR);
  const L = new Float32Array(N);
  const R = new Float32Array(N);
  const S = new Float32Array(N);
  let seed = 7;
  const rnd = () => ((seed = (seed * 16807) % 2147483647) / 2147483647) * 2 - 1;
  const up = KEY[meta.id] ?? 0;
  const hz = (m) => 440 * 2 ** ((m + up - 69) / 12);
  const TAU = Math.PI * 2;

  const add = (t0, len, fn, gain, pan = 0, send = 0) => {
    const s0 = Math.floor(t0 * SR);
    const n = Math.floor(len * SR);
    const gl = gain * Math.cos(((pan + 1) * Math.PI) / 4);
    const gr = gain * Math.sin(((pan + 1) * Math.PI) / 4);
    for (let i = Math.max(0, -s0); i < n && s0 + i < N; i++) {
      const v = fn(i / SR);
      L[s0 + i] += v * gl;
      R[s0 + i] += v * gr;
      S[s0 + i] += v * gain * send;
    }
  };

  const pluck = (f) => (t) => Math.min(1, t * 500) * (Math.exp(-t * 6) * Math.sin(TAU * f * t) + 0.32 * Math.exp(-t * 16) * Math.sin(TAU * f * 3.01 * t) + 0.12 * Math.exp(-t * 26) * Math.sin(TAU * f * 5.4 * t));
  const pad = (f, len) => (t) => {
    const a = Math.min(1, t / 0.5) * Math.min(1, (len - t) / 0.5);
    return a * (Math.sin(TAU * f * t) + 0.4 * Math.sin(TAU * f * 1.003 * t) + 0.22 * Math.sin(TAU * f * 2 * t) + 0.08 * Math.sin(TAU * f * 3 * t));
  };
  const bass = (f, len) => (t) => Math.min(1, t / 0.012) * Math.exp(-t * 2.4) * Math.min(1, (len - t) / 0.06) * (Math.sin(TAU * f * t) + 0.3 * Math.sin(TAU * 2 * f * t));
  const kick = (t) => Math.sin(TAU * (48 * t + (70 * (1 - Math.exp(-t * 30))) / 30)) * Math.exp(-t * 9);
  const noise = (k) => {
    let p = 0;
    return (t) => {
      const n = rnd();
      const h = n - p;
      p = n;
      return h * Math.exp(-t * k);
    };
  };
  const soft = (c) => {
    let lp = 0;
    return () => (lp += c * (rnd() - lp));
  };
  const blip = (f) => (t) => Math.min(1, t * 700) * Math.exp(-t * 15) * (Math.sin(TAU * f * t) + 0.35 * Math.sin(TAU * f * 2 * t) * Math.exp(-t * 20));

  // bed: minor while the slot is shut, major from the first step on
  const minor = [[45, 57, 60, 64], [41, 53, 57, 60]];
  const major = [[48, 55, 60, 64], [43, 55, 59, 62], [45, 57, 60, 64], [41, 57, 60, 65]];
  const t1 = meta.steps[0];
  const tEnd = meta.end;
  const bar = BEAT * 4;
  const chordAt = (t) => (t < t1 - 0.01 ? minor[Math.floor(t / bar) % 2] : t >= tEnd - 0.01 ? major[0] : major[Math.floor((t - t1 + 0.01) / bar) % 4]);
  for (let b = 0; b * BEAT < meta.duration - 0.2; b++) {
    const t = b * BEAT;
    const inBar = t < t1 - 0.01 ? b % 4 : Math.round((t - t1) / BEAT) % 4;
    const [lo, ...ch] = chordAt(t);
    const quiet = t < t1 - 0.01 || t >= tEnd - 0.01;
    if (inBar === 0 && t < tEnd) ch.forEach((m, j) => add(t, bar + 0.1, pad(hz(m), bar + 0.1), 0.026, (j - 1) * 0.5));
    if (inBar === 0 || (inBar === 2 && !quiet)) add(t, 1.1, bass(hz(lo), 1.1), quiet ? 0.13 : 0.19);
    if (t >= tEnd - 0.01) continue;
    const seq = quiet ? [0, null, 2, null, 1, null, 2, null] : [0, 2, 1, 2, 0, 1, 2, 1];
    for (const k of [0, 1]) {
      const n = seq[(inBar * 2 + k) % 8];
      if (n !== null) add(t + (k * BEAT) / 2, 0.8, pluck(hz(ch[n] + 12 + (inBar === 2 && k === 0 && !quiet ? 12 : 0))), k ? 0.045 : 0.062, k ? 0.35 : -0.35, 0.35);
    }
    if (!quiet) {
      if (inBar % 2 === 0) add(t, 0.4, kick, 0.34);
      add(t + BEAT / 2, 0.07, noise(70), 0.028, 0.3);
      if (inBar % 2 === 1) add(t, 0.12, noise(34), 0.035, -0.15, 0.1);
    }
  }
  [48, 60, 64, 67, 72].forEach((m, j) => add(tEnd, meta.duration - tEnd, pad(hz(m), meta.duration - tEnd), 0.034, (j - 2) * 0.3));

  // cues
  const slats = (t0, dir) => {
    for (let i = 0; i < 7; i++) add(t0 + i * 0.042, 0.06, noise(85), 0.05 + 0.012 * (dir > 0 ? i : 6 - i), 0.35);
  };
  for (const e of meta.events) {
    const t = e.t;
    if (e.k === "shut") {
      slats(t, 1);
      add(t + 0.3, 0.5, kick, 0.5, 0.2);
    } else if (e.k === "open") {
      slats(t - 0.05, -1);
      [72, 76, 79, 84].forEach((m, i) => add(t + 0.2 + i * 0.09, 1.4, pluck(hz(m)), 0.07, (i - 1.5) * 0.3, 0.5));
    } else if (e.k === "msg") {
      add(t, 0.25, blip(hz(79)), 0.085, -0.3, 0.25);
      add(t + 0.09, 0.3, blip(hz(84)), 0.085, -0.3, 0.25);
    } else if (e.k === "sent") {
      add(t, 0.3, blip(hz(84)), 0.075, -0.2, 0.3);
    } else if (e.k === "blocked") {
      add(t, 0.4, kick, 0.55, 0.1);
      add(t + 0.13, 0.4, kick, 0.38, 0.1);
      add(t, 0.35, blip(hz(51)), 0.12, 0.1);
    } else if (e.k === "step") {
      const n = soft(0.09);
      add(t - 0.22, 0.44, (x) => n() * Math.sin((x / 0.44) * Math.PI) ** 2 * 3, 0.1, 0, 0.2);
      add(t, 0.9, pluck(hz([72, 74, 76, 79, 84][e.i])), 0.1, 0, 0.45);
    } else if (e.k === "key") {
      add(t, 0.03, noise(190), 0.055 + 0.02 * rnd(), 0.25);
    } else if (e.k === "click") {
      add(t, 0.03, noise(150), 0.13, 0.15);
      add(t, 0.06, blip(hz(88)), 0.028, 0.15);
    } else if (e.k === "ok") {
      add(t, 0.6, pluck(hz(79)), 0.06, 0.25, 0.35);
    } else if (e.k === "ask") {
      add(t, 0.4, blip(hz(76)), 0.08, 0.2, 0.35);
      add(t + 0.14, 0.5, blip(hz(83)), 0.08, 0.2, 0.35);
    } else if (e.k === "approved") {
      [72, 76, 79].forEach((m, i) => add(t + i * 0.08, 1, pluck(hz(m)), 0.085, (i - 1) * 0.3, 0.45));
    } else if (e.k === "fly") {
      const n = soft(0.25);
      add(t, 0.85, (x) => n() * Math.max(0, Math.sin(x * TAU * 5.4)) ** 2 * Math.sin((x / 0.85) * Math.PI) * 2, 0.085, 0, 0.1);
    }
  }

  // echo on the sends, then level and a short fade at the end
  const D = Math.floor(BEAT * 0.75 * SR);
  const echo = new Float32Array(N);
  let lp = 0;
  for (let i = 0; i < N; i++) {
    lp += 0.32 * (S[i] + (i >= D ? echo[i - D] : 0) * 0.36 - lp);
    echo[i] = lp;
    L[i] += echo[i] * 0.5;
    R[i] += (i >= D >> 1 ? echo[i - (D >> 1)] : 0) * 0.5;
  }
  let peak = 0;
  for (let i = 0; i < N; i++) {
    L[i] = Math.tanh(L[i] * 1.15);
    R[i] = Math.tanh(R[i] * 1.15);
    peak = Math.max(peak, Math.abs(L[i]), Math.abs(R[i]));
  }
  const g = 0.8 / peak;
  const buf = Buffer.alloc(44 + N * 4);
  buf.write("RIFF", 0);
  buf.writeUInt32LE(36 + N * 4, 4);
  buf.write("WAVEfmt ", 8);
  buf.writeUInt32LE(16, 16);
  buf.writeUInt16LE(1, 20);
  buf.writeUInt16LE(2, 22);
  buf.writeUInt32LE(SR, 24);
  buf.writeUInt32LE(SR * 4, 28);
  buf.writeUInt16LE(4, 32);
  buf.writeUInt16LE(16, 34);
  buf.write("data", 36);
  buf.writeUInt32LE(N * 4, 40);
  for (let i = 0; i < N; i++) {
    const t = i / SR;
    const f = Math.min(1, t / 0.01) * Math.min(1, (meta.duration - t) / 0.9);
    buf.writeInt16LE(Math.round(L[i] * g * f * 32767), 44 + i * 4);
    buf.writeInt16LE(Math.round(R[i] * g * f * 32767), 46 + i * 4);
  }
  writeFileSync(file, buf);
}
