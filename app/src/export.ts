// Activity log and Report exports as CSV or JSON (pure helpers, tested in export.test.ts).
// Exports hold what the app shows: counts and audit metadata. Audit details never carry message
// content (the sidecar writes ids, keyword ids, tool names and reasons), and nothing here adds any.

import type { AuditEntry, Report } from "./api";

export type ExportFormat = "csv" | "json";

/** Byte order mark: lets Excel open a UTF-8 CSV with Turkish characters intact. */
export const BOM = "\uFEFF";

/**
 * One CSV field: quoted when it holds a comma, quote or line break; a leading = + - @ (or tab /
 * carriage return) gets a ' so a spreadsheet never runs it as a formula.
 */
export function csvCell(v: string | number | boolean | null | undefined): string {
  if (v === null || v === undefined) return "";
  const s = String(v);
  const safe = typeof v === "string" && /^[=+\-@\t\r]/.test(s) ? `'${s}` : s;
  return /[",\n\r]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
}

/** Rows as CSV lines (the first row is the header), CRLF line ends as RFC 4180 has them. */
export function csvLines(rows: (string | number | boolean | null | undefined)[][]): string {
  return rows.map((r) => r.map(csvCell).join(",")).join("\r\n");
}

/** A CSV file: BOM, header, rows, final line end. */
export function csvFile(rows: (string | number | boolean | null | undefined)[][]): string {
  return `${BOM}${csvLines(rows)}\r\n`;
}

export interface AuditLabels {
  actor: (a: string) => string;
  action: (a: string) => string;
  result: (r: string) => string;
  target: (t: string) => string;
}

export interface AuditFilterInfo {
  actor: string;
  action: string;
  target: string;
}

const AUDIT_HEADER = ["time", "actor", "action", "action_name", "target", "target_name", "result", "result_name", "detail"];

/** The Activity log as CSV: raw values for scripts, names for people, side by side. */
export function auditCSV(rows: AuditEntry[], l: AuditLabels): string {
  return csvFile([
    AUDIT_HEADER,
    ...rows.map((e) => [e.ts, l.actor(e.actor), e.action, l.action(e.action), e.target, l.target(e.target), e.result, l.result(e.result), e.detail]),
  ]);
}

/** The Activity log as JSON, with the filter it was taken with. */
export function auditJSON(rows: AuditEntry[], l: AuditLabels, filter: AuditFilterInfo, exportedAt: Date): string {
  return `${JSON.stringify(
    {
      kind: "pigeonhole.activity",
      exported_at: exportedAt.toISOString(),
      filter,
      count: rows.length,
      entries: rows.map((e) => ({
        id: e.id,
        time: e.ts,
        actor: e.actor,
        actor_name: l.actor(e.actor),
        action: e.action,
        action_name: l.action(e.action),
        target: e.target,
        target_name: l.target(e.target),
        result: e.result,
        detail: e.detail,
      })),
    },
    null,
    2,
  )}\n`;
}

/** The report as one CSV file: totals, per period, per agent and per chat, each with its header. */
export function reportCSVFile(rep: Report, chatName: (jid: string) => string): string {
  return `${BOM}${reportSections(rep, chatName).join("\r\n\r\n")}\r\n`;
}

/** The report's CSV sections (also used by Copy as CSV, without the BOM). */
export function reportSections(rep: Report, chatName: (jid: string) => string): string[] {
  const tot = rep.totals;
  return [
    csvLines([["metric", "value"], ...(Object.keys(tot) as (keyof typeof tot)[]).map((k) => [k, tot[k]])]),
    csvLines([["start", "read", "sent", "reactions", "alerts", "denied"], ...rep.buckets.map((b) => [b.start, b.read, b.sent, b.reactions, b.alerts, b.denied])]),
    csvLines([
      ["agent", "calls", "read", "sent", "reactions", "denied", "masked", "last"],
      ...rep.agents.map((a) => [a.name, a.calls, a.read, a.sent, a.reactions, a.denied, a.masked, a.last]),
    ]),
    csvLines([
      ["chat", "jid", "read", "sent", "reactions", "alerts", "calls", "last"],
      ...rep.chats.map((c) => [chatName(c.chat), c.chat, c.read, c.sent, c.reactions, c.alerts, c.calls, c.last]),
    ]),
  ];
}

/** The report as JSON (counts only), chats with their names. */
export function reportJSON(rep: Report, chatName: (jid: string) => string, exportedAt: Date): string {
  return `${JSON.stringify(
    {
      kind: "pigeonhole.report",
      exported_at: exportedAt.toISOString(),
      from: rep.from,
      to: rep.to,
      bucket: rep.bucket,
      totals: rep.totals,
      buckets: rep.buckets,
      agents: rep.agents,
      chats: rep.chats.map((c) => ({ ...c, name: chatName(c.chat) })),
    },
    null,
    2,
  )}\n`;
}

/** Suggested file name: pigeonhole-activity-2026-12-22.csv. */
export function exportFileName(kind: "activity" | "report", format: ExportFormat, on: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `pigeonhole-${kind}-${on.getFullYear()}-${p(on.getMonth() + 1)}-${p(on.getDate())}.${format}`;
}

/** Adds the format's extension when the name in the save dialog lost it. */
export function withExtension(path: string, format: ExportFormat): string {
  return new RegExp(`\\.${format}$`, "i").test(path) ? path : `${path}.${format}`;
}

/**
 * The same checks the Rust command makes before writing (src-tauri/src/export.rs), so a bad
 * path fails with a clear message before any data is sent: absolute (POSIX or Windows), ending
 * in .csv or .json, with a file name.
 */
export function exportPathError(path: string): string | null {
  const absolute = path.startsWith("/") || /^[A-Za-z]:[\\/]/.test(path) || path.startsWith("\\\\");
  if (!absolute) return "not-absolute";
  const name = path.split(/[\\/]/).pop() ?? "";
  const m = /^(.+)\.(csv|json)$/i.exec(name);
  if (!m) return "bad-extension";
  return null;
}
