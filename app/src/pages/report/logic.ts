// Pure helpers for the Report page and the tray summary line (no React).

import type { TFunction } from "i18next";

import type { Report, ReportBucket, ReportTotals } from "../../api";
import { reportSections } from "../../export";

export type Metric = "read" | "sent" | "reactions" | "alerts" | "denied";
export const METRICS: Metric[] = ["read", "sent", "reactions", "alerts", "denied"];

export { niceMax } from "../../ui/charts/scale";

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

/** The report as CSV sections (totals, per period, per agent, per chat): counts only. */
export function reportCSV(rep: Report, chatName: (jid: string) => string): string {
  return `${reportSections(rep, chatName).join("\r\n\r\n")}\r\n`;
}

/** Local YYYY-MM-DD. */
export function isoDay(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}`;
}
