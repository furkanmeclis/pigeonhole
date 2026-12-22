import { describe, expect, it, vi, beforeEach } from "vitest";

vi.mock("@tauri-apps/api/core", () => ({ invoke: vi.fn() }));

const { approveConnect, denyConnect, connectRequests } = vi.hoisted(() => ({
  approveConnect: vi.fn(async (..._a: unknown[]) => ({ agent: { id: "a1" } })),
  denyConnect: vi.fn(async (..._a: unknown[]) => ({ ok: true })),
  connectRequests: vi.fn(async () => [] as unknown[]),
}));
vi.mock("./api", async (orig) => {
  const real = await orig<typeof import("./api")>();
  return { ...real, api: { ...real.api, approveConnect, denyConnect, connectRequests } };
});
vi.mock("./events", async (orig) => {
  const real = await orig<typeof import("./events")>();
  return { ...real, subscribe: vi.fn(() => () => {}) };
});

import { ApiError, type Agent, type AIClient, type ConnectRequest, type SseEvent } from "./api";
import {
  ConnectRequests,
  agentsForClient,
  approveRequest,
  clientActions,
  clientErrorText,
  clientHintKey,
  clientSetup,
  denyRequest,
  processText,
  requestsFromEvent,
  sortClients,
  suggestName,
} from "./connect";

const req = (id: string, client = "Claude Code"): ConnectRequest => ({
  id,
  kind: "oauth",
  client_name: client,
  code: "K7P-Q2M",
  created_at: "2026-12-22T10:00:00Z",
  expires_at: "2026-12-22T10:10:00Z",
  process: null,
});

function fakeStream() {
  let fn: ((ev: SseEvent) => void) | null = null;
  return {
    events: (f: (ev: SseEvent) => void) => {
      fn = f;
      return () => {
        fn = null;
      };
    },
    emit: (event: string, data: unknown) => fn?.({ event, data: typeof data === "string" ? data : JSON.stringify(data) }),
  };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe("ConnectRequests", () => {
  it("loads the pending list, then follows connect_requests events", async () => {
    const s = fakeStream();
    const load = vi.fn(async () => [req("r1")]);
    const store = new ConnectRequests(load, s.events);
    const seen: ConnectRequest[][] = [];
    store.watch((rs) => seen.push(rs));
    await flush();
    expect(store.current.map((r) => r.id)).toEqual(["r1"]);

    // A second client asks: the SSE event carries the whole list.
    s.emit("connect_requests", { requests: [req("r1"), req("r2", "Codex")] });
    expect(store.current.map((r) => r.id)).toEqual(["r1", "r2"]);
    // Answered or expired: gone.
    s.emit("connect_requests", { requests: [] });
    expect(store.current).toEqual([]);
    expect(seen.length).toBe(3);
  });

  it("refetches on reconnect and ignores other or malformed events", async () => {
    const s = fakeStream();
    const load = vi.fn(async () => [] as ConnectRequest[]);
    const store = new ConnectRequests(load, s.events);
    store.watch(() => {});
    await flush();
    expect(load).toHaveBeenCalledTimes(1);
    s.emit("open", "");
    await flush();
    expect(load).toHaveBeenCalledTimes(2);
    s.emit("audit", { requests: [req("x")] });
    s.emit("connect_requests", "{not json");
    s.emit("connect_requests", { requests: "nope" });
    expect(store.current).toEqual([]);
  });

  it("keeps the last list when loading fails", async () => {
    const s = fakeStream();
    let fail = false;
    const store = new ConnectRequests(async () => {
      if (fail) throw new Error("down");
      return [req("r1")];
    }, s.events);
    store.watch(() => {});
    await flush();
    fail = true;
    await store.refresh();
    expect(store.current.map((r) => r.id)).toEqual(["r1"]);
  });

  it("forget drops one request locally", async () => {
    const s = fakeStream();
    const store = new ConnectRequests(async () => [req("r1"), req("r2")], s.events);
    store.watch(() => {});
    await flush();
    store.forget("r1");
    expect(store.current.map((r) => r.id)).toEqual(["r2"]);
  });
});

describe("requestsFromEvent", () => {
  it("only reads connect_requests events", () => {
    expect(requestsFromEvent({ event: "connect_requests", data: JSON.stringify({ requests: [req("a")] }) })?.[0].id).toBe("a");
    expect(requestsFromEvent({ event: "state", data: "{}" })).toBeUndefined();
  });
});

describe("approve and deny", () => {
  beforeEach(() => {
    approveConnect.mockClear();
    denyConnect.mockClear();
  });
  it("sends the owner's choices to the control API", async () => {
    await approveRequest("r1", "claude-code", ["p1"], true);
    expect(approveConnect).toHaveBeenCalledWith("r1", "claude-code", ["p1"], true, null);
  });
  it("denies with one call", async () => {
    await denyRequest("r9");
    expect(denyConnect).toHaveBeenCalledWith("r9");
  });
});

describe("clientSetup", () => {
  const url = "http://127.0.0.1:47821/mcp";
  it("uses each client's documented commands and never a token", () => {
    expect(clientSetup("claude-code", url, "/b").commands).toEqual([`claude mcp add --transport http --scope user pigeonhole ${url}`]);
    expect(clientSetup("codex", url, "/b").commands).toEqual([`codex mcp add pigeonhole --url ${url}`, "codex mcp login pigeonhole"]);
    expect(clientSetup("opencode", url, "/b").commands).toEqual([`opencode mcp add pigeonhole --url ${url} --global`, "opencode mcp auth pigeonhole"]);
    for (const k of ["claude-code", "codex", "opencode", "claude-desktop", "other"] as const) {
      const s = JSON.stringify(clientSetup(k, url, "/b"));
      expect(s).not.toMatch(/token|Bearer|wag_|PIGEONHOLE_AGENT_TOKEN/i);
    }
  });
  it("runs the stdio bridge for Claude Desktop", () => {
    const cfg = JSON.parse(clientSetup("claude-desktop", url, "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed").config!);
    expect(cfg.mcpServers.pigeonhole).toEqual({
      command: "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed",
      args: ["mcp-stdio", "--client-name", "Claude Desktop"],
    });
  });
});

describe("suggestName", () => {
  it("makes a short slug from the reported name", () => {
    expect(suggestName("Claude Code")).toBe("claude-code");
    expect(suggestName("  Çağrı's   Agent!! ")).toBe("cagri-s-agent");
    expect(suggestName("🙂")).toBe("agent");
    expect(suggestName("x".repeat(100)).length).toBe(40);
  });
});

describe("processText", () => {
  const t = ((k: string, o?: Record<string, string>) => (o ? `${k}:${JSON.stringify(o)}` : k)) as unknown as Parameters<typeof processText>[1];
  const claude = "/Applications/Claude.app/Contents/MacOS/Claude";
  it("is unknown without a path", () => {
    expect(processText(null, t)).toBe("connect.request.unknownProcess");
    expect(processText({ trust: "unknown" }, t)).toBe("connect.request.unknownProcess");
    expect(processText({ app: "/Applications/Claude.app", trust: "developer_id" }, t)).toBe("connect.request.unknownProcess");
  });
  it("always shows the executable path, not only the bundle", () => {
    const s = processText({ path: claude, app: "/Applications/Claude.app", trust: "developer_id", signer: "Developer ID Application: X (T)", team_id: "T" }, t);
    expect(s).toContain(`"path":"${claude}"`);
    expect(s).toContain("connect.request.trust.developerId");
    expect(s).toContain("Developer ID Application: X (T)");
  });
  it("names a signer only for a verified Developer ID", () => {
    for (const trust of ["untrusted_signature", "unsigned", "unknown", "apple_system", "os_system"] as const) {
      const s = processText({ path: "/tmp/x", trust, signer: "Developer ID Application: Forged (F)", team_id: "F" }, t);
      expect(s).not.toContain("Forged");
      expect(s).not.toContain("developerId");
    }
    // developer_id without a team is not claimed either.
    expect(processText({ path: "/tmp/x", trust: "developer_id", signer: "S" }, t)).toContain("connect.request.trust.untrusted");
  });
  it("labels Apple-signed shells and interpreters as system tools", () => {
    for (const path of ["/usr/bin/curl", "/usr/bin/osascript", "/usr/bin/python3", "/bin/zsh"]) {
      const s = processText({ path, trust: "apple_system", generic_tool: true }, t);
      expect(s).toContain("connect.request.trust.systemTool");
      expect(s).toContain(path);
    }
    expect(processText({ path: "/usr/bin/shasum", trust: "apple_system" }, t)).toContain("connect.request.trust.appleSystem");
    // A non-Apple interpreter keeps its trust label and says it runs any script.
    const brew = processText({ path: "/opt/homebrew/bin/python3.13", trust: "untrusted_signature", generic_tool: true }, t);
    expect(brew).toContain("connect.request.trust.untrusted");
    expect(brew).toContain("connect.request.genericTool");
  });
  it("labels Windows signatures", () => {
    const ps = String.raw`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`;
    expect(processText({ path: ps, trust: "os_system", generic_tool: true }, t)).toContain("connect.request.trust.osSystemTool");
    expect(processText({ path: String.raw`C:\Windows\explorer.exe`, trust: "os_system" }, t)).toContain("connect.request.trust.osSystem");
    const claude = String.raw`C:\Users\x\AppData\Local\AnthropicClaude\claude.exe`;
    const s = processText({ path: claude, trust: "verified_publisher", signer: "Anthropic, PBC" }, t);
    expect(s).toContain("connect.request.trust.verifiedPublisher");
    expect(s).toContain("Anthropic, PBC");
    // A verified publisher without a signer name is not claimed.
    expect(processText({ path: claude, trust: "verified_publisher" }, t)).toContain("connect.request.trust.untrusted");
    // A Windows publisher may be a script host too.
    const node = processText({ path: String.raw`C:\Program Files\nodejs\node.exe`, trust: "verified_publisher", signer: "OpenJS Foundation", generic_tool: true }, t);
    expect(node).toContain("connect.request.genericTool");
  });
});

describe("detected AI clients", () => {
  const client = (id: string, state: AIClient["state"]): AIClient => ({
    id,
    name: id,
    installed: state !== "not_installed",
    config_path: `/home/u/${id}.json`,
    transport: "http",
    state,
  });
  const tt = ((k: string, o?: Record<string, unknown>) => `${k}${o ? JSON.stringify(o) : ""}`) as unknown as Parameters<typeof clientErrorText>[2];

  it("offer the action that fits the state", () => {
    expect(clientActions(client("a", "ready"))).toEqual(["connect"]);
    expect(clientActions(client("a", "connected"))).toEqual(["remove"]);
    expect(clientActions(client("a", "outdated"))).toEqual(["update", "remove"]);
    expect(clientActions(client("a", "conflict"))).toEqual(["replace"]);
    expect(clientActions(client("a", "not_installed"))).toEqual([]);
    expect(clientActions(client("a", "error"))).toEqual([]);
  });

  it("list installed clients first, in the sidecar's order", () => {
    const cs = [client("a", "not_installed"), client("b", "ready"), client("c", "not_installed"), client("d", "connected")];
    expect(sortClients(cs).map((c) => c.id)).toEqual(["b", "d", "a", "c"]);
  });

  it("have a hint for every client the sidecar knows", () => {
    for (const id of ["claude-code", "claude-desktop", "codex", "cursor", "opencode"]) expect(clientHintKey(id)).toBe(`connect.clients.hint.${id}`);
    expect(clientHintKey("other")).toBeNull();
  });

  it("explain refusals by their code", () => {
    const c = client("cursor", "ready");
    expect(clientErrorText(new ApiError(422, "unsafe config file: x", { code: "unsafe" }), c, tt)).toContain("connect.clients.errors.unsafe");
    expect(clientErrorText(new ApiError(422, "config file: /home/u/cursor.json: invalid JSON at byte 3", { code: "config" }), c, tt)).toBe(
      'connect.clients.errors.config{"path":"/home/u/cursor.json","message":"invalid JSON at byte 3"}',
    );
    expect(clientErrorText(new ApiError(409, "x", { code: "not_installed" }), c, tt)).toContain("notInstalled");
    expect(clientErrorText(new ApiError(500, "boom", { code: "failed" }), c, tt)).toContain("connect.clients.errors.failed");
    expect(clientErrorText(new TypeError("fetch"), c, tt)).toBe("errors.network");
  });
});

describe("agentsForClient", () => {
  const agent = (id: string, client: string, auth: Agent["auth"], revoked = false): Agent => ({
    id,
    name: id,
    can_write: false,
    created_at: "",
    revoked_at: revoked ? "2026-01-01T00:00:00Z" : null,
    project_ids: [],
    auth,
    client,
  });
  const agents = [
    agent("desk", "Claude Desktop", "device"),
    agent("code", "Claude Code (pigeonhole)", "oauth"),
    agent("codex", "codex", "oauth"),
    agent("manual", "", "manual"),
    agent("named", "Claude Desktop", "manual"),
    agent("old", "Claude Desktop", "device", true),
    agent("other", "Some Tool", "oauth"),
  ];
  it("links only active agents approved through that client", () => {
    const ids = (c: { id: string; name: string }) => agentsForClient(agents, c).map((a) => a.id);
    expect(ids({ id: "claude-desktop", name: "Claude Desktop" })).toEqual(["desk"]);
    expect(ids({ id: "claude-code", name: "Claude Code" })).toEqual(["code"]);
    expect(ids({ id: "codex", name: "Codex" })).toEqual(["codex"]);
    expect(ids({ id: "cursor", name: "Cursor" })).toEqual([]);
  });
});
