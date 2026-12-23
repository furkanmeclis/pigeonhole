// The tray's quiet hours line: "Quiet hours until 09:00" while quiet hours close sending.

import type { TFunction } from "i18next";

import type { QuietState } from "../api";

/** The time sending reopens: "09:00" today, "Mon 09:00" on another day. */
export function untilText(until: string, lang: string, now: Date = new Date()): string {
  const d = new Date(until);
  if (Number.isNaN(d.getTime())) return "";
  const time = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).format(d);
  if (d.toDateString() === now.toDateString()) return time;
  return `${new Intl.DateTimeFormat(lang, { weekday: "short" }).format(d)} ${time}`;
}

/** null while sending is open (or quiet hours are off). */
export function quietLine(q: QuietState | undefined, t: TFunction, lang: string, now: Date = new Date()): string | null {
  if (!q?.enabled || q.open) return null;
  return q.until ? t("tray.quietUntil", { time: untilText(q.until, lang, now) }) : t("tray.quietNoEnd");
}
