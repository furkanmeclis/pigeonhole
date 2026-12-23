import { describe, expect, it, vi } from "vitest";

vi.mock("@tauri-apps/api/core", () => ({ invoke: vi.fn() }));

import { SseParser, backoffDelay } from "./api";

describe("SseParser", () => {
  it("parses events split across chunks and ignores heartbeats", () => {
    const p = new SseParser();
    const got = [
      ...p.push('event: state\ndata: {"state":"connected"}\n\n: heartbeat\n\nevent: moni'),
      ...p.push('tors\r\ndata: {"count":2}\r\n\r\n'),
    ];
    expect(got).toEqual([
      { event: "state", data: '{"state":"connected"}' },
      { event: "monitors", data: '{"count":2}' },
    ]);
  });

  it("joins multi-line data, defaults the event name and handles a missing space", () => {
    const p = new SseParser();
    expect(p.push("data:a\ndata: b\n\n")).toEqual([{ event: "message", data: "a\nb" }]);
  });

  it("emits nothing until the blank line and drops events without data", () => {
    const p = new SseParser();
    expect(p.push("event: audit\ndata: {}")).toEqual([]);
    expect(p.push("\n")).toEqual([]);
    expect(p.push("\n")).toEqual([{ event: "audit", data: "{}" }]);
    expect(p.push("event: lonely\n\n")).toEqual([]);
    // the next event does not inherit the dropped event's name
    expect(p.push("data: x\n\n")).toEqual([{ event: "message", data: "x" }]);
  });

  it("keeps agent-provided text verbatim (no interpretation)", () => {
    const p = new SseParser();
    const d = JSON.stringify({ detail: "purpose=<img src=x onerror=alert(1)>" });
    expect(p.push(`event: audit\ndata: ${d}\n\n`)[0].data).toBe(d);
  });
});

describe("backoffDelay", () => {
  it("doubles up to 30 s", () => {
    expect([0, 1, 2, 3, 4, 5, 6, 10].map(backoffDelay)).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000, 30000]);
  });
});
