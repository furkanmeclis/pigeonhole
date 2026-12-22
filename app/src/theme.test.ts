import { describe, expect, it } from "vitest";

import { isUiLocale, isUiTheme, resolveLang, resolveTheme } from "./theme";

describe("resolveTheme", () => {
  it("explicit choice wins over the system", () => {
    expect(resolveTheme("light", true)).toBe("light");
    expect(resolveTheme("dark", false)).toBe("dark");
  });
  it("system follows prefers-color-scheme", () => {
    expect(resolveTheme("system", true)).toBe("dark");
    expect(resolveTheme("system", false)).toBe("light");
  });
});

describe("resolveLang", () => {
  it("explicit choice wins", () => {
    expect(resolveLang("en", ["tr-TR"])).toBe("en");
    expect(resolveLang("tr", ["en-US"])).toBe("tr");
  });
  it("system uses the first supported OS language", () => {
    expect(resolveLang("system", ["tr-TR", "en-US"])).toBe("tr");
    expect(resolveLang("system", ["de-DE", "tr"])).toBe("tr");
    expect(resolveLang("system", ["en-GB", "tr-TR"])).toBe("en");
    expect(resolveLang("system", ["de-DE"])).toBe("en");
    expect(resolveLang("system", [])).toBe("en");
    expect(resolveLang("system", ["TR_tr"])).toBe("tr");
  });
});

describe("guards", () => {
  it("accept only known values", () => {
    expect(["system", "light", "dark"].every(isUiTheme)).toBe(true);
    expect(isUiTheme("blue")).toBe(false);
    expect(["system", "en", "tr"].every(isUiLocale)).toBe(true);
    expect(isUiLocale("de")).toBe(false);
  });
});
