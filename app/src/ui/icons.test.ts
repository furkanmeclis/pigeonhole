import { describe, expect, it } from "vitest";

import en from "../i18n/locales/en.json";
import { ACTIONS } from "../pages/Audit.actions";
import { ACTION_ICONS, actionIcon, RESULT_ICONS, resultIcon, STATE_ICONS } from "./icons";

const TONES = ["accent", "success", "warning", "error", "secondary"];

describe("audit action icons", () => {
  it("cover every action the Activity filter offers", () => {
    for (const a of ACTIONS) {
      const m = ACTION_ICONS[a];
      expect(m, a).toBeDefined();
      expect(m.icon, a).toBeTruthy();
      expect(TONES, a).toContain(m.tone);
    }
  });
  it("cover every action that has a translated name", () => {
    for (const a of Object.keys(en.audit.actions)) expect(ACTION_ICONS, a).toHaveProperty([a]);
  });
  it("map nothing that is not an action", () => {
    expect(Object.keys(ACTION_ICONS).sort()).toEqual([...ACTIONS].sort());
  });
  it("fall back to a neutral icon for an unknown action", () => {
    expect(actionIcon("something.new").tone).toBe("secondary");
    expect(actionIcon("kill_switch").tone).toBe("error");
  });
});

describe("result and state icons", () => {
  it("cover every translated result", () => {
    for (const r of Object.keys(en.audit.results)) expect(RESULT_ICONS, r).toHaveProperty([r]);
    expect(resultIcon("weird").tone).toBe("secondary");
  });
  it("color states by meaning", () => {
    expect(STATE_ICONS.connected.tone).toBe("success");
    expect(STATE_ICONS.waiting_qr.tone).toBe("warning");
    expect(STATE_ICONS.disconnected.tone).toBe("error");
  });
});
