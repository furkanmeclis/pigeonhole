import { describe, expect, it } from "vitest";

import { foldKeyword, keywordProblem, permissionNote, toggleCategory } from "./logic";

describe("settings logic", () => {
  it("toggles categories in display order without duplicates", () => {
    const all = ["iban", "tckn", "card", "phone", "email"];
    expect(toggleCategory(["iban", "card"], "email", true, all)).toEqual(["iban", "card", "email"]);
    expect(toggleCategory(["email", "iban"], "tckn", true, all)).toEqual(["iban", "tckn", "email"]);
    expect(toggleCategory(["iban", "card"], "iban", false, all)).toEqual(["card"]);
    expect(toggleCategory(["iban"], "iban", true, all)).toEqual(["iban"]);
  });
  it("folds keywords like the sidecar", () => {
    expect(foldKeyword("İSTANBUL")).toBe("istanbul");
    expect(foldKeyword("Işık")).toBe("isik");
    expect(foldKeyword("  ŞİKAYET   ediyorum ")).toBe("sikayet ediyorum");
    expect(foldKeyword("résumé")).toBe("resume");
  });
  it("checks a new keyword", () => {
    const words = [{ id: "kw_1", text: "Acil", mode: "word" as const, projects: [] }];
    expect(keywordProblem(words, "ACİL", "word", 100)).toBe("duplicate");
    expect(keywordProblem(words, "ACİL", "contains", 100)).toBe("");
    expect(keywordProblem(words, "  ", "word", 100)).toBe("empty");
    expect(keywordProblem(words, "a".repeat(101), "word", 100)).toBe("tooLong");
    expect(keywordProblem(words, "fatura", "word", 1)).toBe("full");
  });
});

describe("notification permission note", () => {
  it("names existing strings for every answer", async () => {
    const en = (await import("../../i18n/locales/en.json")).default as Record<string, unknown>;
    const get = (k: string) => k.split(".").reduce<unknown>((o, p) => (o as Record<string, unknown> | undefined)?.[p], en);
    for (const p of ["granted", "denied", "unknown", "unavailable"] as const) {
      const n = permissionNote(p);
      expect(typeof get(n.title), n.title).toBe("string");
      if (n.hint) expect(typeof get(n.hint), n.hint).toBe("string");
    }
    expect(permissionNote("granted").status).toBe("success");
    expect(permissionNote("unavailable")).toMatchObject({ status: "warning", hint: "settings.notifications.unavailableHint" });
    expect(permissionNote("denied")).toMatchObject({ status: "warning", hint: "settings.notifications.deniedHint" });
  });
});
