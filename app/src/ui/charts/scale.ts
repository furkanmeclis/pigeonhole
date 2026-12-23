// Pure chart math (tested in scale.test.ts).

/** A round axis maximum at or above n (1, 2, 5 × 10^k), at least 1. */
export function niceMax(n: number): number {
  if (n <= 1) return 1;
  const p = 10 ** Math.floor(Math.log10(n));
  for (const m of [1, 2, 5, 10]) if (m * p >= n) return m * p;
  return 10 * p;
}

/** Points of a sparkline in a w × h box (1px inset so the stroke is not clipped). */
export function sparkPoints(values: number[], w: number, h: number): [number, number][] {
  if (values.length === 0) return [];
  const max = Math.max(1, ...values);
  const inset = 1.5;
  const step = values.length > 1 ? (w - 2 * inset) / (values.length - 1) : 0;
  return values.map((v, i) => [inset + (values.length > 1 ? i * step : (w - 2 * inset) / 2), inset + (h - 2 * inset) * (1 - Math.max(0, v) / max)]);
}

/** SVG path "M x y L …" through the points. */
export function linePath(pts: [number, number][]): string {
  return pts.map(([x, y], i) => `${i ? "L" : "M"}${x.toFixed(1)} ${y.toFixed(1)}`).join(" ");
}

/** Shares of a stacked bar, in order, summing to 1 (all zero when the total is 0). */
export function shares(values: number[]): number[] {
  const total = values.reduce((s, v) => s + Math.max(0, v), 0);
  return values.map((v) => (total > 0 ? Math.max(0, v) / total : 0));
}
