import { describe, expect, it } from "vitest";
import type { TFunction } from "i18next";

import type { Report, ReportTotals } from "../../api";
import { bucketLabel, isoDay, niceMax, reportCSV, trayLine } from "./logic";

const zero: ReportTotals = { agents: 0, calls: 0, read: 0, sent: 0, reactions: 0, mark_read: 0, alerts: 0, denied: 0, quiet_refused: 0, queued: 0, transcriptions: 0, masked: 0 };
const t = ((k: string, o?: Record<string, unknown>) => {
  if (k === "report.tray.line") return `Today: ${String(o?.parts)}`;
  const n = Number(o?.count);
  const word = k.split(".").pop() ?? "";
  return `${n} ${n === 1 ? word.replace(/s$/, "") : word}`;
}) as unknown as TFunction;

describe("report helpers", () => {
  it("rounds the axis", () => {
    expect([0, 1, 3, 7, 10, 11, 41, 99, 120, 501].map(niceMax)).toEqual([1, 1, 5, 10, 10, 20, 50, 100, 200, 1000]);
  });
  it("labels buckets", () => {
    expect(bucketLabel({ start: new Date(2026, 11, 22, 9).toISOString(), read: 0, sent: 0, reactions: 0, alerts: 0, denied: 0 }, "hour", "en")).toBe("09");
    expect(bucketLabel({ start: new Date(2026, 11, 22).toISOString(), read: 0, sent: 0, reactions: 0, alerts: 0, denied: 0 }, "day", "en")).toBe("22 Tue");
    expect(isoDay(new Date(2026, 0, 5))).toBe("2026-01-05");
  });
  it("builds the tray line", () => {
    expect(trayLine(zero, t)).toBeNull();
    expect(trayLine(null, t)).toBeNull();
    expect(trayLine({ ...zero, calls: 9, agents: 3, read: 41, sent: 6, alerts: 1 }, t)).toBe("Today: 3 agents · 41 read · 6 sent · 1 alert");
    expect(trayLine({ ...zero, calls: 1, agents: 1 }, t)).toBe("Today: 1 agent · 0 read · 0 sent");
  });
  it("exports CSV without formulas", () => {
    const rep: Report = {
      from: "a",
      to: "b",
      bucket: "hour",
      totals: { ...zero, sent: 2 },
      buckets: [{ start: "2026-12-22T09:00:00Z", read: 1, sent: 2, reactions: 0, alerts: 0, denied: 0 }],
      agents: [{ name: "=bot", calls: 1, read: 1, sent: 2, reactions: 0, denied: 0, masked: 0, last: "x", series: [1] }],
      chats: [{ chat: "1@s.whatsapp.net", read: 1, sent: 2, reactions: 0, alerts: 0, calls: 3, last: "x" }],
    };
    const csv = reportCSV(rep, () => 'Ali, "the" boss');
    expect(csv).toContain("sent,2");
    expect(csv).toContain("'=bot,1");
    expect(csv).toContain('"Ali, ""the"" boss",1@s.whatsapp.net,1,2');
  });
});
