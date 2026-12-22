import { describe, expect, it } from "vitest";

import { BRAND, colors, CONTRAST_PAIRS } from "./colors";
import { contrast } from "./contrast";

describe("contrast()", () => {
  it("matches known WCAG ratios", () => {
    expect(contrast("#000000", "#ffffff")).toBeCloseTo(21, 5);
    expect(contrast("#ffffff", "#ffffff")).toBeCloseTo(1, 5);
    expect(contrast("#767676", "#ffffff")).toBeCloseTo(4.54, 2);
  });
});

describe("Pigeonhole theme colors", () => {
  it("keeps the logo colors where the brand shows", () => {
    expect(colors["--color-accent"]).toEqual([BRAND.sky, BRAND.sky]);
    expect(colors["--color-success"]).toEqual([BRAND.mint, BRAND.mint]);
    expect(colors["--color-warning"]).toEqual([BRAND.amber, BRAND.amber]);
    expect(colors["--color-error"][1]).toBe(BRAND.coral);
    expect(colors["--color-background-body"][1]).toBe(BRAND.navy);
    expect(colors["--color-text-primary"][0]).toBe(BRAND.navy);
  });

  for (const [mode, i] of [["light", 0], ["dark", 1]] as const) {
    describe(`${mode} mode`, () => {
      for (const p of CONTRAST_PAIRS) {
        it(`${p.fg} on ${p.bg} ≥ ${p.min}:1`, () => {
          const r = contrast(colors[p.fg][i], colors[p.bg][i]);
          expect(r, `${colors[p.fg][i]} on ${colors[p.bg][i]} = ${r.toFixed(2)}`).toBeGreaterThanOrEqual(p.min);
        });
      }
    });
  }
});
