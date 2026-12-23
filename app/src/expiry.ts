// Time-limited agent access: the owner's duration choices and how the remaining time reads.

export const DURATIONS = ["none", "1h", "8h", "today", "7d", "custom"] as const;
export type Duration = (typeof DURATIONS)[number];

const HOUR = 60 * 60 * 1000;

/** Local midnight at the end of now's day. */
export function endOfToday(now: Date): Date {
  return new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 0, 0, 0, 0);
}

/** The limit a choice means at now; null = no limit. custom is a local "YYYY-MM-DDTHH:mm". */
export function expiryFor(d: Duration, now: Date, custom?: string): Date | null {
  switch (d) {
    case "none":
      return null;
    case "1h":
      return new Date(now.getTime() + HOUR);
    case "8h":
      return new Date(now.getTime() + 8 * HOUR);
    case "today":
      return endOfToday(now);
    case "7d":
      return new Date(now.getFullYear(), now.getMonth(), now.getDate() + 7, now.getHours(), now.getMinutes());
    case "custom": {
      if (!custom) return null;
      const t = new Date(custom);
      return Number.isNaN(t.getTime()) ? null : t;
    }
  }
}

/** Why a choice cannot be used (the sidecar refuses the same): "" when fine. */
export function expiryProblem(d: Duration, now: Date, custom?: string): "" | "missing" | "past" | "tooFar" {
  if (d !== "custom") return "";
  const at = expiryFor(d, now, custom);
  if (!at) return "missing";
  if (at.getTime() <= now.getTime()) return "past";
  if (at.getTime() > now.getTime() + 366 * 24 * HOUR) return "tooFar";
  return "";
}

/** The value for a local date-time input: "YYYY-MM-DDTHH:mm". */
export function localInput(d: Date): string {
  const p = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

export type ExpiryStatus = { kind: "none" } | { kind: "expired" } | { kind: "left"; value: number; unit: "minute" | "hour" | "day" };

/** How long an agent's access has left. A revoked agent whose limit had passed "expired". */
export function expiryStatus(expiresAt: string | null | undefined, revokedAt: string | null | undefined, now: Date): ExpiryStatus {
  if (!expiresAt) return { kind: "none" };
  const at = new Date(expiresAt).getTime();
  if (revokedAt) return new Date(revokedAt).getTime() >= at ? { kind: "expired" } : { kind: "none" };
  const left = at - now.getTime();
  if (left <= 0) return { kind: "expired" };
  const min = Math.ceil(left / 60000);
  if (min < 60) return { kind: "left", value: min, unit: "minute" };
  const h = Math.round(min / 60);
  if (h < 48) return { kind: "left", value: h, unit: "hour" };
  return { kind: "left", value: Math.round(h / 24), unit: "day" };
}

/** "in 3 hours" in the UI language. */
export function inText(s: Extract<ExpiryStatus, { kind: "left" }>, lang: string): string {
  return new Intl.RelativeTimeFormat(lang, { numeric: "always" }).format(s.value, s.unit);
}

/** A limit moved later by one day (from now if it already passed). */
export function extendByDay(expiresAt: string, now: Date): Date {
  const base = Math.max(new Date(expiresAt).getTime(), now.getTime());
  return new Date(base + 24 * HOUR);
}
