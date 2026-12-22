import { describe, expect, it } from "vitest";
import type { TFunction } from "i18next";

import { quietLine, untilText } from "./quiet";

const t = ((k: string, o?: Record<string, unknown>) => (o ? `${k}:${JSON.stringify(o)}` : k)) as unknown as TFunction;

describe("tray quiet hours line", () => {
  const now = new Date(2026, 11, 28, 7, 0);
  it("shows the time today and the weekday otherwise", () => {
    expect(untilText(new Date(2026, 11, 28, 9, 0).toISOString(), "en", now)).toBe("09:00");
    expect(untilText(new Date(2026, 11, 29, 9, 5).toISOString(), "en", now)).toBe("Tue 09:05");
  });
  it("only while sending is closed", () => {
    const base = { enabled: true, mode: "allow" as const, queue: false, open: false, until: new Date(2026, 11, 28, 9, 0).toISOString() };
    expect(quietLine(base, t, "en", now)).toBe('tray.quietUntil:{"time":"09:00"}');
    expect(quietLine({ ...base, until: null }, t, "en", now)).toBe("tray.quietNoEnd");
    expect(quietLine({ ...base, open: true }, t, "en", now)).toBeNull();
    expect(quietLine({ ...base, enabled: false }, t, "en", now)).toBeNull();
    expect(quietLine(undefined, t, "en", now)).toBeNull();
  });
});
