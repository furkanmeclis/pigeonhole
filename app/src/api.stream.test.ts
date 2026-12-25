import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tauri-apps/api/core", () => ({
  invoke: vi.fn(async () => ({ port: 47822, token: "test-token", mcp_port: 47821, bridge_path: "/x" })),
}));

import { ApiError, parseResponse, stream, type SseEvent } from "./api";

const enc = new TextEncoder();

/** A text/event-stream response whose body yields `chunks`, then ends or hangs until aborted. */
function sseResponse(chunks: string[], signal: AbortSignal | undefined, end: boolean): Response {
  let i = 0;
  const body = new ReadableStream<Uint8Array>({
    pull(ctl) {
      if (i < chunks.length) {
        ctl.enqueue(enc.encode(chunks[i++]));
        return;
      }
      if (end) {
        ctl.close();
        return;
      }
      return new Promise<void>((_, reject) => {
        signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
      });
    },
  });
  return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
}

describe("stream", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it("reconnects after the server ends the stream and stops on close", async () => {
    const calls: RequestInit[] = [];
    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      calls.push(init);
      const n = calls.length;
      return sseResponse([`event: tick\ndata: ${n}\n\n`], init.signal ?? undefined, n === 1);
    });
    vi.stubGlobal("fetch", fetchMock);

    const events: SseEvent[] = [];
    const opened = vi.fn();
    const close = stream("/api/events", { onEvent: (e) => events.push(e), onOpen: opened });

    await vi.advanceTimersByTimeAsync(10);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(events).toEqual([{ event: "tick", data: "1" }]);
    expect((calls[0].headers as Record<string, string>)["X-Control-Token"]).toBe("test-token");

    // first backoff is 1 s
    await vi.advanceTimersByTimeAsync(1000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(events.map((e) => e.data)).toEqual(["1", "2"]);
    expect(opened).toHaveBeenCalledTimes(2);

    close();
    expect(calls[1].signal?.aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("reports a drop and retries when the request fails", async () => {
    let n = 0;
    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      n++;
      if (n === 1) throw new TypeError("network down");
      return sseResponse([], init.signal ?? undefined, false);
    });
    vi.stubGlobal("fetch", fetchMock);
    const dropped = vi.fn();
    const opened = vi.fn();
    const close = stream("/api/events", { onEvent: () => {}, onDrop: dropped, onOpen: opened });
    await vi.advanceTimersByTimeAsync(10);
    expect(dropped).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(opened).toHaveBeenCalledTimes(1);
    close();
  });
});

describe("a stream that goes silent", () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  // WebKit opens at most 6 connections to the sidecar for all windows together. An abandoned
  // stream keeps its connection, so a few of them block every other request.
  it("closes its connection before it reconnects", async () => {
    const signals: AbortSignal[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url: string, init: RequestInit) => {
        signals.push(init.signal!);
        return sseResponse([], init.signal ?? undefined, false);
      }),
    );
    const dropped = vi.fn();
    const close = stream("/api/events", { onEvent: () => {}, onDrop: dropped });

    // 45 s of silence and 1 s of backoff per round
    await vi.advanceTimersByTimeAsync(4 * 47_000);
    expect(signals.length).toBeGreaterThanOrEqual(4);
    expect(dropped).toHaveBeenCalledTimes(signals.length - 1);
    expect(signals.filter((s) => !s.aborted)).toHaveLength(1);
    expect(signals[signals.length - 1].aborted).toBe(false);

    close();
    expect(signals.every((s) => s.aborted)).toBe(true);
  });
});

describe("parseResponse", () => {
  it("returns JSON bodies", () => {
    expect(parseResponse(200, true, "OK", '{"a":1}')).toEqual({ a: 1 });
    expect(parseResponse(204, true, "No Content", "")).toBeNull();
  });
  it("uses the server's error text", () => {
    expect(() => parseResponse(400, false, "Bad Request", '{"error":"bad phone"}')).toThrow("bad phone");
  });
  it("turns a non-JSON body into an ApiError with status and text", () => {
    try {
      parseResponse(502, false, "Bad Gateway", "<html>upstream down</html>");
      expect.unreachable();
    } catch (e) {
      expect(e).toBeInstanceOf(ApiError);
      expect((e as ApiError).status).toBe(502);
      expect((e as ApiError).message).toBe("HTTP 502: <html>upstream down</html>");
    }
  });
  it("falls back to the status text", () => {
    expect(() => parseResponse(500, false, "Internal Server Error", "{}")).toThrow("Internal Server Error");
  });
});
