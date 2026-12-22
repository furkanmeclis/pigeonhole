// Pure helpers for the Privacy and Alerts settings.

import type { KeywordMode, KeywordWord } from "../../api";
import type { NotificationPermission } from "../../shell";

/** Turns category `cat` on or off, keeping `order` (display order) and no duplicates. */
export function toggleCategory(current: string[], cat: string, on: boolean, order: string[]): string[] {
  const set = new Set(current);
  if (on) set.add(cat);
  else set.delete(cat);
  return order.filter((c) => set.has(c));
}

const FOLD: Record<string, string> = {
  ı: "i", İ: "i", I: "i", ş: "s", Ş: "s", ğ: "g", Ğ: "g", ç: "c", Ç: "c", ö: "o", Ö: "o", ü: "u", Ü: "u",
};

/** The sidecar's keyword folding: lower case, no diacritics (İ, I and ı are all i), one space. */
export function foldKeyword(s: string): string {
  const mapped = [...s].map((c) => FOLD[c] ?? c).join("");
  return mapped
    .toLowerCase()
    .normalize("NFD")
    .replace(/\p{Mn}/gu, "")
    .replace(/\s+/g, " ")
    .trim();
}

export const MAX_KEYWORD_LEN = 100;

/** Why `text` cannot be added to `words` ("" if it can). */
export function keywordProblem(words: KeywordWord[], text: string, mode: KeywordMode, max: number): "" | "empty" | "tooLong" | "duplicate" | "full" {
  const f = foldKeyword(text);
  if (!f) return "empty";
  if ([...text.trim()].length > MAX_KEYWORD_LEN) return "tooLong";
  if (words.length >= max) return "full";
  if (words.some((w) => w.mode === mode && foldKeyword(w.text) === f)) return "duplicate";
  return "";
}

/** What Settings → Notifications says about the system permission (i18n keys). */
export function permissionNote(p: NotificationPermission): { status: "success" | "warning"; title: string; hint?: string } {
  switch (p) {
    case "granted":
      return { status: "success", title: "settings.notifications.granted" };
    case "unavailable":
      return { status: "warning", title: "settings.notifications.unavailable", hint: "settings.notifications.unavailableHint" };
    case "denied":
      return { status: "warning", title: "settings.notifications.denied", hint: "settings.notifications.deniedHint" };
    default:
      return { status: "warning", title: "settings.notifications.unknown", hint: "settings.notifications.deniedHint" };
  }
}
