// Pure helpers for Settings → Quiet hours: the same checks the sidecar makes (internal/quiet),
// presets, copying a day, and the plain-language summary.

import type { QuietConfig, QuietRange } from "../../api";

export const MAX_RANGES = 6;
const DAY = 24 * 60;
const WEEK = 7 * DAY;

/** Minutes after midnight of a strict "HH:MM" (00:00–23:59), or null. */
export function minutes(hm: string): number | null {
  const m = /^(\d\d):(\d\d)$/.exec(hm);
  if (!m) return null;
  const h = Number(m[1]);
  const mi = Number(m[2]);
  return h > 23 || mi > 59 ? null : h * 60 + mi;
}

/** Whether a range runs past midnight into the next day. */
export function crossesMidnight(r: QuietRange): boolean {
  const a = minutes(r.from);
  const b = minutes(r.to);
  return a !== null && b !== null && b < a;
}

export type DayProblem = "" | "format" | "empty" | "overlap" | "tooMany";

export interface Problems {
  days: DayProblem[];
  /** Allow mode with no range at all: agents could never send. */
  noRanges: boolean;
  any: boolean;
}

/** What is wrong with a week, per day (the first problem of each day), like the sidecar's Validate. */
export function quietProblems(days: QuietRange[][], enabled: boolean, mode: string): Problems {
  const out: DayProblem[] = days.map(() => "");
  const spans: { s: number; e: number; d: number }[] = [];
  let n = 0;
  days.forEach((rs, d) => {
    if (rs.length > MAX_RANGES) out[d] = "tooMany";
    for (const r of rs) {
      const a = minutes(r.from);
      const b = minutes(r.to);
      if (a === null || b === null) {
        out[d] ||= "format";
        continue;
      }
      if (a === b) {
        out[d] ||= "empty";
        continue;
      }
      const e = b < a ? b + DAY : b;
      spans.push({ s: d * DAY + a, e: d * DAY + e, d });
      n++;
    }
  });
  for (const sp of [...spans]) if (sp.e > WEEK) spans.push({ s: sp.s - WEEK, e: sp.e - WEEK, d: sp.d });
  spans.sort((x, y) => x.s - y.s);
  for (let i = 1; i < spans.length; i++) {
    if (spans[i].s < spans[i - 1].e) {
      out[spans[i].d] ||= "overlap";
      out[spans[i - 1].d] ||= "overlap";
    }
  }
  const noRanges = enabled && mode === "allow" && n === 0;
  return { days: out, noRanges, any: noRanges || out.some((p) => p !== "") };
}

export type PresetId = "weekdays" | "everyday";

/** Presets: they replace the week's ranges; the mode stays as chosen. */
export function preset(id: PresetId): QuietRange[][] {
  return Array.from({ length: 7 }, (_, d) =>
    id === "weekdays" ? (d < 5 ? [{ from: "09:00", to: "18:00" }] : []) : [{ from: "08:00", to: "22:00" }],
  );
}

/** Every day gets a copy of day `from`'s ranges. */
export function copyDayToAll(days: QuietRange[][], from: number): QuietRange[][] {
  return days.map(() => days[from].map((r) => ({ ...r })));
}

/** A new range for a day: after the day's last range if there is room, else 09:00–17:00. */
export function nextRange(rs: QuietRange[]): QuietRange {
  const last = rs.length ? minutes(rs[rs.length - 1].to) : null;
  if (last !== null && last > 0 && last <= 22 * 60) {
    const hm = (m: number) => `${String(Math.floor(m / 60)).padStart(2, "0")}:${String(m % 60).padStart(2, "0")}`;
    return { from: hm(last + 60), to: hm(Math.min(last + 120, 23 * 60 + 59)) };
  }
  return { from: "09:00", to: "17:00" };
}

/** Short weekday names, Monday first, in the UI language. */
export function dayNames(lang: string, width: "short" | "long" = "short"): string[] {
  const f = new Intl.DateTimeFormat(lang, { weekday: width });
  return Array.from({ length: 7 }, (_, d) => f.format(new Date(2026, 11, 28 + d)));
}

const rangeText = (r: QuietRange) => `${r.from}–${r.to}`;

/**
 * Groups consecutive days with the same ranges: [["Mon–Fri", "09:00–18:00"], …]. Days without
 * ranges are left out; a week where every day is the same gives one group with `everyDay`.
 */
export function scheduleGroups(days: QuietRange[][], names: string[]): { days: string; hours: string; everyDay: boolean }[] {
  const key = (rs: QuietRange[]) => rs.map(rangeText).join(", ");
  const keys = days.map(key);
  if (keys[0] && keys.every((k) => k === keys[0])) return [{ days: "", hours: keys[0], everyDay: true }];
  const out: { days: string; hours: string; everyDay: boolean }[] = [];
  let i = 0;
  while (i < 7) {
    let j = i;
    while (j + 1 < 7 && keys[j + 1] === keys[i]) j++;
    if (keys[i]) out.push({ days: i === j ? names[i] : `${names[i]}–${names[j]}`, hours: keys[i], everyDay: false });
    i = j + 1;
  }
  return out;
}

/** The plain-language summary line's parts (the component words them with i18n). */
export function summaryParts(c: QuietConfig, names: string[], everyDay: string): string {
  return scheduleGroups(c.days, names)
    .map((g) => (g.everyDay ? `${everyDay} ${g.hours}` : `${g.days} ${g.hours}`))
    .join("; ");
}
