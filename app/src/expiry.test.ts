import { describe, expect, it } from "vitest";

import { endOfToday, expiryFor, expiryProblem, expiryStatus, extendByDay, inText, localInput } from "./expiry";

const now = new Date(2026, 11, 22, 14, 30);

describe("agent time limits", () => {
  it("turns a choice into a time", () => {
    expect(expiryFor("none", now)).toBeNull();
    expect(expiryFor("1h", now)?.getTime()).toBe(now.getTime() + 3600_000);
    expect(expiryFor("8h", now)?.getHours()).toBe(22);
    expect(expiryFor("today", now)).toEqual(new Date(2026, 11, 23));
    expect(endOfToday(new Date(2026, 11, 31, 23, 59))).toEqual(new Date(2027, 0, 1));
    expect(expiryFor("7d", now)).toEqual(new Date(2026, 11, 29, 14, 30));
    expect(expiryFor("custom", now, "2026-12-24T09:00")).toEqual(new Date(2026, 11, 24, 9, 0));
    expect(expiryFor("custom", now, "")).toBeNull();
  });
  it("checks a custom time", () => {
    expect(expiryProblem("1h", now)).toBe("");
    expect(expiryProblem("custom", now, "")).toBe("missing");
    expect(expiryProblem("custom", now, "2026-12-22T14:00")).toBe("past");
    expect(expiryProblem("custom", now, "2028-01-01T00:00")).toBe("tooFar");
    expect(expiryProblem("custom", now, localInput(new Date(2026, 11, 25, 8, 5)))).toBe("");
    expect(localInput(new Date(2026, 0, 2, 3, 4))).toBe("2026-01-02T03:04");
  });
  it("says how long is left", () => {
    const at = (ms: number) => new Date(now.getTime() + ms).toISOString();
    expect(expiryStatus(null, null, now)).toEqual({ kind: "none" });
    expect(expiryStatus(at(-1), null, now)).toEqual({ kind: "expired" });
    expect(expiryStatus(at(90_000), null, now)).toEqual({ kind: "left", value: 2, unit: "minute" });
    expect(expiryStatus(at(3 * 3600_000), null, now)).toEqual({ kind: "left", value: 3, unit: "hour" });
    expect(expiryStatus(at(7 * 24 * 3600_000), null, now)).toEqual({ kind: "left", value: 7, unit: "day" });
    // Revoked by hand before the limit: not "expired".
    expect(expiryStatus(at(3600_000), at(0), now)).toEqual({ kind: "none" });
    expect(expiryStatus(at(0), at(1000), now)).toEqual({ kind: "expired" });
    expect(inText({ kind: "left", value: 3, unit: "hour" }, "en")).toBe("in 3 hours");
  });
  it("extends by a day", () => {
    expect(extendByDay(new Date(2026, 11, 23).toISOString(), now)).toEqual(new Date(2026, 11, 24));
    expect(extendByDay(new Date(2026, 11, 1).toISOString(), now).getTime()).toBe(now.getTime() + 86400_000);
  });
});
