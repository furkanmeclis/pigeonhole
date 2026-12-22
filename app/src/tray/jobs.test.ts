import { createInstance } from "i18next";
import { describe, expect, it } from "vitest";

import en from "../i18n/locales/en.json";
import tr from "../i18n/locales/tr.json";
import { isTranscriptAction } from "../pages/Audit.actions";
import { jobsLine } from "./jobs";

function tFor(lng: "en" | "tr") {
  const i = createInstance();
  void i.init({ resources: { en: { translation: en }, tr: { translation: tr } }, lng, initAsync: false, interpolation: { escapeValue: false } });
  return i.t;
}

describe("jobs line", () => {
  const t = tFor("en");
  it("no line when idle", () => expect(jobsLine({ running: 0, queued: 0 }, t)).toBeNull());
  it("counts running and queued", () => {
    expect(jobsLine({ running: 1, queued: 0 }, t)).toBe("Transcribing 1 voice message…");
    expect(jobsLine({ running: 1, queued: 2 }, t)).toBe("Transcribing 3 messages…");
  });
  it("speaks Turkish", () => {
    const tt = tFor("tr");
    expect(jobsLine({ running: 0, queued: 1 }, tt)).toBe("1 sesli mesaj yazıya dökülüyor…");
    expect(jobsLine({ running: 2, queued: 0 }, tt)).toBe("2 mesaj yazıya dökülüyor…");
  });
  it("transcript actions get a badge", () => {
    expect(isTranscriptAction("transcribe.run")).toBe(true);
    expect(isTranscriptAction("get_transcript")).toBe(true);
    expect(isTranscriptAction("transcribe")).toBe(true);
    expect(isTranscriptAction("send_message")).toBe(false);
    expect(isTranscriptAction("extension.update")).toBe(false);
  });
});
