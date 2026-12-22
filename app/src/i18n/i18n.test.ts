import { readdirSync, readFileSync, statSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";

import en from "./locales/en.json";
import tr from "./locales/tr.json";
import { ACTIONS } from "../pages/Audit.actions";

type Tree = { [k: string]: string | Tree };

function flatten(t: Tree, prefix = ""): Map<string, string> {
  const out = new Map<string, string>();
  for (const [k, v] of Object.entries(t)) {
    const key = prefix ? `${prefix}.${k}` : k;
    if (typeof v === "string") out.set(key, v);
    else for (const [k2, v2] of flatten(v, key)) out.set(k2, v2);
  }
  return out;
}

const EN = flatten(en as Tree);
const TR = flatten(tr as Tree);
const has = (m: Map<string, string>, k: string) => m.has(k) || m.has(`${k}_other`);
const vars = (s: string) => [...s.matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]).sort();

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((f) => {
    const p = join(dir, f);
    if (statSync(p).isDirectory()) return sources(p);
    return /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) ? [p] : [];
  });
}

describe("locales", () => {
  it("en and tr have exactly the same keys", () => {
    expect([...TR.keys()].sort()).toEqual([...EN.keys()].sort());
  });

  it("no empty strings and the same placeholders in both languages", () => {
    for (const [k, v] of EN) {
      expect(v.trim(), k).not.toBe("");
      expect(TR.get(k)!.trim(), k).not.toBe("");
      expect(vars(TR.get(k)!), k).toEqual(vars(v));
    }
  });

  it("Turkish says agent, as the navigation does, never ajan", () => {
    for (const [k, v] of TR) expect(v, k).not.toMatch(/(^|[^\p{L}'])[Aa]jan/u);
  });

  it("every static key used in the source exists", () => {
    const src = join(__dirname, "..");
    const missing: string[] = [];
    let seen = 0;
    for (const f of sources(src)) {
      for (const m of readFileSync(f, "utf8").matchAll(/\bt\(\s*"([^"]+)"/g)) {
        seen++;
        if (!has(EN, m[1])) missing.push(`${f}: ${m[1]}`);
      }
    }
    expect(seen).toBeGreaterThan(100); // the scan itself works
    expect(missing).toEqual([]);
  });

  it("dynamic key families are complete", () => {
    for (const p of ["connection", "projects", "agents", "audit", "monitors", "settings"]) {
      expect(has(EN, `nav.${p}`), p).toBe(true);
      expect(has(EN, `pageHint.${p}`), p).toBe(true);
    }
    for (const s of ["connected", "connecting", "waiting_qr", "disconnected", "logged_out", "unknown"]) expect(has(EN, `state.${s}`), s).toBe(true);
    for (const k of ["contact", "group"]) expect(has(EN, `projects.kind.${k}`)).toBe(true);
    for (const r of ["ok", "error", "denied", "attempt", "reuse"]) expect(has(EN, `audit.results.${r}`)).toBe(true);
    for (const a of ACTIONS) expect(has(EN, `audit.actions.${a}`), a).toBe(true);
    for (const k of ["manual", "oauth", "device"]) expect(has(EN, `agents.auth.${k}`), k).toBe(true);
    for (const k of ["claudeCode", "codex", "opencode", "other"]) expect(has(EN, `connect.prompts.${k}`), k).toBe(true);
    for (const k of ["oauth", "device"]) expect(has(EN, `connect.request.kind.${k}`), k).toBe(true);
  });
});
