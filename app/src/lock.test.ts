import { describe, expect, it } from "vitest";

import { lockView } from "./lock";
import type { UpdateState } from "./updates";

const base: UpdateState = {
  current: "0.0.2",
  available: null,
  required: null,
  newer_data: null,
  checking: false,
  last_checked: null,
  phase: "idle",
  downloaded: 0,
  total: null,
  error: null,
};
const required = { minimum_version: "0.0.9", reason: { en: "Security fix.", tr: "Güvenlik düzeltmesi." } };

describe("lockView", () => {
  it("is open by default and for an ordinary update", () => {
    expect(lockView(null, "en")).toBeNull();
    expect(lockView(base, "en")).toBeNull();
    expect(lockView({ ...base, available: { version: "0.0.3", notes: "", date: null, one_way: true } }, "en")).toBeNull();
  });

  it("shows the reason in the window's language, and the other one if it is missing", () => {
    expect(lockView({ ...base, required }, "tr")).toEqual({ kind: "required", minimum: "0.0.9", reason: "Güvenlik düzeltmesi." });
    expect(lockView({ ...base, required }, "en")).toMatchObject({ reason: "Security fix." });
    expect(lockView({ ...base, required: { ...required, reason: { en: "Only English.", tr: "" } } }, "tr")).toMatchObject({ reason: "Only English." });
  });

  it("names the version that last used the data", () => {
    expect(lockView({ ...base, newer_data: { app_version: "0.0.9" } }, "en")).toEqual({ kind: "newerData", version: "0.0.9" });
    expect(lockView({ ...base, newer_data: { app_version: null } }, "en")).toEqual({ kind: "newerData", version: null });
  });

  it("a required update comes first: it also solves newer data", () => {
    expect(lockView({ ...base, required, newer_data: { app_version: "0.0.9" } }, "en")).toMatchObject({ kind: "required" });
  });
});
