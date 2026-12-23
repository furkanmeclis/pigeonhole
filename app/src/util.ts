import type { TFunction } from "i18next";

import { ApiError } from "./api";

/** Localized date + time. */
export function formatDateTime(ts: string | null | undefined, lang: string): string {
  if (!ts) return "";
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  return new Intl.DateTimeFormat(lang, { dateStyle: "medium", timeStyle: "short" }).format(d);
}

/** Localized time with seconds (audit rows). */
export function formatTime(ts: string, lang: string): string {
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  const sameDay = d.toDateString() === new Date().toDateString();
  return new Intl.DateTimeFormat(lang, sameDay ? { timeStyle: "medium" } : { dateStyle: "short", timeStyle: "medium" }).format(d);
}

/** A user-facing message for a failed request. Server texts are English; known ones are translated. */
export function errorText(e: unknown, t: TFunction): string {
  if (e instanceof ApiError) {
    const m = e.message.toLowerCase();
    if (m.includes("username not found")) return t("errors.usernameNotFound");
    if (m.includes("invalid username")) return t("errors.badUsername");
    if (isUsernameKeyError(e)) return t("errors.usernameKey");
    if (m.includes("not on whatsapp")) return t("errors.notOnWhatsApp");
    if (m.includes("invalid phone") || m.includes("bad number") || m.includes("phone number")) return t("errors.badNumber");
    if (e.status === 409 || m.includes("not connected")) return t("errors.notConnected");
    if (e.status === 401) return t("errors.unauthorized");
    return t("errors.server", { message: e.message });
  }
  return t("errors.network");
}

/** The account has a username key and it was missing or wrong. */
export function isUsernameKeyError(e: unknown): boolean {
  return e instanceof ApiError && e.message.toLowerCase().includes("username key");
}

/** Whether the text typed to find a contact is a username (they have a letter) and not a number. */
export function looksLikeUsername(s: string): boolean {
  return /[a-z]/i.test(s) || s.trim().startsWith("@");
}

/** What identifies a contact in lists: the number, or the username when the number is hidden. */
export function contactId(m: { pn: string; username: string }): string {
  return m.pn ? formatPhone(m.pn) : m.username ? `@${m.username}` : "";
}

/** "+90 555 000 00 11" → "+905550000011" for comparisons. */
export function digits(s: string): string {
  return s.replace(/[^\d]/g, "");
}

/** Groups a +90 number as +90 555 000 00 00 for display; other numbers are returned as is. */
export function formatPhone(pn: string): string {
  const m = /^\+90(\d{3})(\d{3})(\d{2})(\d{2})$/.exec(pn);
  return m ? `+90 ${m[1]} ${m[2]} ${m[3]} ${m[4]}` : pn;
}
