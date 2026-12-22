import { describe, expect, it } from "vitest";

import { ApiError, type TranscribeState } from "../api";
import { checklist, formatBytes, isRedactState, missingFromError, modelLabelKey, toggleCategory } from "./Extensions.logic";

function state(whisper: boolean, ffmpeg: boolean, present: boolean, model = "base"): TranscribeState {
  return {
    config: {
      enabled: false,
      projects: null,
      language: "auto",
      max_seconds: 600,
      model,
      model_path: model === "custom" ? "/m.bin" : "",
      whisper_path: "",
      ffmpeg_path: "",
      concurrency: 1,
      video: true,
      keyframes: false,
      keyframe_every_s: 10,
    },
    discovery: {
      whisper: { name: "whisper-cli", path: whisper ? "/opt/homebrew/bin/whisper-cli" : "", version: "", found: whisper },
      ffmpeg: { name: "ffmpeg", path: ffmpeg ? "/opt/homebrew/bin/ffmpeg" : "", version: "7.1", found: ffmpeg },
      brew: true,
      install_command: "",
    },
    models: [{ id: "base", size: 147951465, speed: "fast", quality: "good", present, recommended: true }],
    ram_bytes: 8 << 30,
    jobs: { running: 0, queued: 0 },
    download: null,
  };
}

describe("extensions logic", () => {
  it("checklist is ready only when all three are present", () => {
    expect(checklist(state(true, true, true))).toEqual({ whisper: true, ffmpeg: true, model: true, ready: true });
    expect(checklist(state(false, true, true)).ready).toBe(false);
    expect(checklist(state(true, false, true)).ready).toBe(false);
    expect(checklist(state(true, true, false))).toEqual({ whisper: true, ffmpeg: true, model: false, ready: false });
    // a custom model counts as present once configured (the sidecar checks the file on save)
    expect(checklist(state(true, true, false, "custom")).ready).toBe(true);
  });
  it("formats sizes", () => {
    expect(formatBytes(147951465)).toBe("148 MB");
    expect(formatBytes(1624555275)).toBe("1.6 GB");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(2048)).toBe("2 KB");
  });
  it("reads missing items from a 409", () => {
    expect(missingFromError({ status: 409, body: { error: "setup_incomplete", missing: ["whisper", "model"] } })).toEqual(["whisper", "model"]);
    expect(missingFromError(new ApiError(409, "setup_incomplete", { error: "setup_incomplete", missing: ["ffmpeg"] }))).toEqual(["ffmpeg"]);
    expect(missingFromError(new ApiError(400, "bad"))).toEqual([]);
    expect(missingFromError({ status: 409, body: { missing: ["x", 3] } })).toEqual(["x"]);
    expect(missingFromError("nope")).toEqual([]);
  });
  it("labels the recommended model", () => {
    expect(modelLabelKey({ id: "base", size: 1, speed: "", quality: "", present: false, recommended: true })).toBe("extensions.transcribe.model.recommended");
    expect(modelLabelKey({ id: "small", size: 1, speed: "", quality: "", present: false, recommended: false })).toBe("extensions.transcribe.model.plain");
  });
});

describe("masking logic", () => {
  it("tells the masking state apart from the transcription state", () => {
    expect(isRedactState({ id: "redact", config: { enabled: false, projects: null, categories: [] }, categories: [] })).toBe(true);
    expect(isRedactState({ config: {}, discovery: {} })).toBe(false);
    expect(isRedactState(null)).toBe(false);
  });
  it("toggles categories in display order without duplicates", () => {
    const all = ["iban", "tckn", "card", "phone", "email"];
    expect(toggleCategory(["iban", "card"], "email", true, all)).toEqual(["iban", "card", "email"]);
    expect(toggleCategory(["email", "iban"], "tckn", true, all)).toEqual(["iban", "tckn", "email"]);
    expect(toggleCategory(["iban", "card"], "iban", false, all)).toEqual(["card"]);
    expect(toggleCategory(["iban"], "iban", true, all)).toEqual(["iban"]);
  });
});
