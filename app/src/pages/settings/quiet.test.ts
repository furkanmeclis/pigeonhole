import { describe, expect, it } from "vitest";

import { copyDayToAll, dayNames, minutes, nextRange, preset, quietProblems, scheduleGroups, summaryParts } from "./quiet";

const empty = () => Array.from({ length: 7 }, () => [] as { from: string; to: string }[]);

describe("quiet hours logic", () => {
  it("parses strict HH:MM", () => {
    expect(minutes("09:30")).toBe(570);
    expect(minutes("9:30")).toBeNull();
    expect(minutes("24:00")).toBeNull();
    expect(minutes("23:60")).toBeNull();
  });

  it("finds the same problems as the sidecar", () => {
    const d = empty();
    d[0] = [
      { from: "09:00", to: "12:00" },
      { from: "11:00", to: "13:00" },
    ];
    d[1] = [{ from: "10:00", to: "10:00" }];
    d[2] = [{ from: "9:00", to: "10:00" }];
    d[3] = Array.from({ length: 7 }, (_, i) => ({ from: `0${i}:00`, to: `0${i}:30` }));
    const p = quietProblems(d, true, "allow");
    expect(p.days.slice(0, 4)).toEqual(["overlap", "empty", "format", "tooMany"]);
    expect(p.any).toBe(true);
  });

  it("checks overlaps across midnight and from Sunday into Monday", () => {
    const d = empty();
    d[6] = [{ from: "22:00", to: "06:00" }];
    d[0] = [{ from: "05:00", to: "08:00" }];
    expect(quietProblems(d, true, "block").days[0]).toBe("overlap");
    d[0] = [{ from: "06:00", to: "08:00" }]; // touching is fine
    expect(quietProblems(d, true, "block").any).toBe(false);
  });

  it("allow mode needs a range once enabled", () => {
    expect(quietProblems(empty(), true, "allow").noRanges).toBe(true);
    expect(quietProblems(empty(), false, "allow").any).toBe(false);
    expect(quietProblems(empty(), true, "block").any).toBe(false);
  });

  it("presets, copy and new ranges", () => {
    const w = preset("weekdays");
    expect(w[0]).toEqual([{ from: "09:00", to: "18:00" }]);
    expect(w[5]).toEqual([]);
    expect(preset("everyday").every((r) => r[0].from === "08:00" && r[0].to === "22:00")).toBe(true);
    const c = copyDayToAll(w, 0);
    expect(c[6]).toEqual([{ from: "09:00", to: "18:00" }]);
    c[6][0].from = "10:00";
    expect(c[0][0].from).toBe("09:00"); // copies, not shared objects
    expect(nextRange([{ from: "09:00", to: "12:00" }])).toEqual({ from: "13:00", to: "14:00" });
    expect(nextRange([])).toEqual({ from: "09:00", to: "17:00" });
  });

  it("summarises the week", () => {
    const names = dayNames("en");
    expect(names[0]).toBe("Mon");
    expect(scheduleGroups(preset("weekdays"), names)).toEqual([{ days: "Mon–Fri", hours: "09:00–18:00", everyDay: false }]);
    const cfg = { enabled: true, mode: "allow" as const, queue: false, days: preset("everyday") };
    expect(summaryParts(cfg, names, "every day")).toBe("every day 08:00–22:00");
    const d = preset("weekdays");
    d[5] = [{ from: "10:00", to: "14:00" }];
    expect(summaryParts({ ...cfg, days: d }, names, "every day")).toBe("Mon–Fri 09:00–18:00; Sat 10:00–14:00");
  });
});
