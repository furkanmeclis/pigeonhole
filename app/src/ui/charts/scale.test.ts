import { describe, expect, it } from "vitest";

import { linePath, niceMax, shares, sparkPoints } from "./scale";

describe("chart scale", () => {
  it("rounds axis maxima", () => {
    expect([0, 1, 3, 7, 10, 11, 41].map(niceMax)).toEqual([1, 1, 5, 10, 10, 20, 50]);
  });
  it("spreads sparkline points over the box, highest at the top", () => {
    const pts = sparkPoints([0, 5, 10], 103, 23);
    expect(pts[0][0]).toBeCloseTo(1.5);
    expect(pts[2][0]).toBeCloseTo(101.5);
    expect(pts[2][1]).toBeCloseTo(1.5);
    expect(pts[0][1]).toBeCloseTo(21.5);
    expect(linePath(pts)).toMatch(/^M1\.5 21\.5 L/);
  });
  it("draws a flat line for all zeros and centers a single point", () => {
    expect(sparkPoints([0, 0], 10, 10).every(([, y]) => y === 8.5)).toBe(true);
    expect(sparkPoints([3], 10, 10)[0][0]).toBe(5);
    expect(sparkPoints([], 10, 10)).toEqual([]);
  });
  it("splits a stacked bar into shares", () => {
    expect(shares([1, 3])).toEqual([0.25, 0.75]);
    expect(shares([0, 0])).toEqual([0, 0]);
  });
});
