// Pure helpers for the Report page and the tray summary line (no React).

import type { TFunction } from "i18next";

import type { Report, ReportBucket, ReportTotals } from "../../api";

export type Metric = "read" | "sent" | "reactions" | "alerts" | "denied";
export const METRICS: Metric[] = ["read", "sent", "reactions", "alerts", "denied"];

/** A round axis maximum at or above n (1, 2, 5 × 10^k), at least 1. */
export function niceMax(n: number): number {
  if (n <= 1) return 1;
  const p = 10 ** Math.floor(Math.log10(n));
  for (const m of [1, 2, 5, 10]) if (m * p >= n) return m * p;
  return 10 * p;
}

/** Chart bar label: "09" for hours, "Mon 22" for days. */
export function bucketLabel(b: ReportBucket, kind: Report["bucket"], lang: string): string {
  const d = new Date(b.start);
  if (kind === "hour") return String(d.getHours()).padStart(2, "0");
  return new Intl.DateTimeFormat(lang, { weekday: "short", day: "numeric" }).format(d);
}

/** Today's tray line: "Today: 3 agents · 41 read · 6 sent · 1 alert"; null when nothing happened. */
export function trayLine(tot: ReportTotals | null | undefined, t: TFunction): string | null {
  if (!tot || tot.calls + tot.alerts === 0) return null;
  const parts = [
    t("report.tray.agents", { count: tot.agents }),
    t("report.tray.read", { count: tot.read }),
    t("report.tray.sent", { count: tot.sent }),
  ];
  if (tot.alerts > 0) parts.push(t("report.tray.alerts", { count: tot.alerts }));
  return t("report.tray.line", { parts: parts.join(" · ") });
}

function csvCell(v: string | number): string {
  const s = String(v);
  // Quote when needed; a leading =,+,-,@ would run as a formula in a spreadsheet.
  const safe = /^[=+\-@]/.test(s) ? `'${s}` : s;
  return /[",\n\r]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
}

function csvRows(rows: (string | number)[][]): string {
  return rows.map((r) => r.map(csvCell).join(",")).join("\n");
}

/** The report as CSV sections (totals, per period, per agent, per chat): counts only. */
export function reportCSV(rep: Report, chatName: (jid: string) => string): string {
  const tot = rep.totals;
  const sections = [
    csvRows([["metric", "value"], ...(Object.keys(tot) as (keyof ReportTotals)[]).map((k) => [k, tot[k]])]),
    csvRows([["start", "read", "sent", "reactions", "alerts", "denied"], ...rep.buckets.map((b) => [b.start, b.read, b.sent, b.reactions, b.alerts, b.denied])]),
    csvRows([
      ["agent", "calls", "read", "sent", "reactions", "denied", "masked", "last"],
      ...rep.agents.map((a) => [a.name, a.calls, a.read, a.sent, a.reactions, a.denied, a.masked, a.last]),
    ]),
    csvRows([["chat", "jid", "read", "sent", "reactions", "alerts", "calls", "last"], ...rep.chats.map((c) => [chatName(c.chat), c.chat, c.read, c.sent, c.reactions, c.alerts, c.calls, c.last])]),
  ];
  return `${sections.join("\n\n")}\n`;
}

/** Local YYYY-MM-DD. */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}
