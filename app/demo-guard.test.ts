import { describe, expect, it } from "vitest";
import { assertDemoAllowed } from "./demo-guard";

describe("assertDemoAllowed", () => {
  it("allows normal builds", () => {
    expect(() => assertDemoAllowed({})).not.toThrow();
    expect(() => assertDemoAllowed({ TAURI_ENV_DEBUG: "false" })).not.toThrow();
  });
  it("allows demo only in Tauri debug builds", () => {
    expect(() => assertDemoAllowed({ VITE_DEMO: "1", TAURI_ENV_DEBUG: "true" })).not.toThrow();
  });
  it("refuses demo in release and plain builds", () => {
    expect(() => assertDemoAllowed({ VITE_DEMO: "1", TAURI_ENV_DEBUG: "false" })).toThrow(/never ships/);
    expect(() => assertDemoAllowed({ VITE_DEMO: "1" })).toThrow(/never ships/);
  });
});
