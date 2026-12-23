// A stand-in for the sidecar's control API, for screenshots only.
//
// It serves the built app frontend and answers the control API from memory with invented data,
// so the real UI can be photographed without a WhatsApp account, a paired phone or a running
// sidecar. Nothing here talks to WhatsApp or to the Pigeonhole data folder.

import http from "node:http";
import { readFile } from "node:fs/promises";
import path from "node:path";

const TYPES = { ".html": "text/html; charset=utf-8", ".js": "text/javascript", ".css": "text/css", ".png": "image/png", ".svg": "image/svg+xml", ".woff2": "font/woff2", ".json": "application/json" };

const HOME = "/Users/ornek";
const BRIDGE = "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed";

const CLIENTS = [
  { id: "claude-code", name: "Claude Code", config_path: `${HOME}/.claude.json`, transport: "http" },
  { id: "claude-desktop", name: "Claude Desktop", config_path: `${HOME}/Library/Application Support/Claude/claude_desktop_config.json`, transport: "stdio" },
  { id: "codex", name: "Codex", config_path: `${HOME}/.codex/config.toml`, transport: "http" },
  { id: "cursor", name: "Cursor", config_path: `${HOME}/.cursor/mcp.json`, transport: "http" },
  { id: "opencode", name: "OpenCode", config_path: `${HOME}/.config/opencode/opencode.json`, transport: "http" },
];

export function createState(seed = {}) {
  let n = 100;
  const id = (p) => `${p}_${(n++).toString(36)}`;
  const base = seed.clock ? Date.parse(seed.clock) : null;
  const ms = () => base ?? Date.now();
  const now = () => new Date(ms()).toISOString();
  const s = {
    status: {
      state: "connected",
      phone: "+90 555 000 00 00",
      connected_since: new Date(ms() - 3 * 3600_000).toISOString(),
      monitors: 0,
      held: 0,
      dropped: 0,
      kill: false,
      version: "0.0.1",
      risk_ack: true,
      mcp_port: 47821,
      quiet: { enabled: false, mode: "allow", queue: true, open: true, until: null },
    },
    settings: {
      limits_agent_per_min: 6,
      limits_agent_per_hour: 60,
      limits_chat_per_hour: 20,
      limits_account_per_day: 200,
      retention_messages_days: 30,
      retention_audit_days: 90,
      kill_blocks_reading: false,
      system_notifications: false,
      ui_locale: seed.lang ?? "tr",
      ui_theme: seed.theme ?? "light",
    },
    projects: (seed.projects ?? []).map((p) => ({ color: "", notes: "", archived: false, created_at: now(), members: [], ...p, id: p.id ?? id("prj") })),
    groups: seed.groups ?? [],
    numbers: seed.numbers ?? {},
    agents: (seed.agents ?? []).map((a) => ({ can_write: false, created_at: now(), revoked_at: null, project_ids: [], auth: "oauth", expires_at: null, ...a, id: a.id ?? id("agt") })),
    requests: [],
    monitors: seed.monitors ?? [],
    audit: (seed.audit ?? []).map((a, i) => ({ id: 1000 - i, detail: "", target: "", result: "ok", ...a })),
    clients: CLIENTS.map((c) => {
      const st = seed.clients?.[c.id] ?? "ready";
      return { ...c, installed: st !== "not_installed", state: st };
    }),
    masking: { config: { enabled: false, projects: null, categories: ["iban", "tckn", "card"], ...(seed.masking ?? {}) }, categories: ["iban", "tckn", "card", "phone", "email"] },
    keywords: { config: { enabled: false, notify: false, words: [], ...(seed.keywords ?? {}) }, max_words: 50 },
    quiet: {
      config: { enabled: false, mode: "allow", queue: true, days: Array.from({ length: 7 }, () => [{ from: "09:00", to: "18:00" }]), ...(seed.quiet ?? {}) },
      state: { enabled: false, mode: "allow", queue: true, open: true, until: null, ...(seed.quietState ?? {}) },
      max_ranges: 4,
      pending: 0,
    },
    queue: seed.queue ?? [],
    usage: seed.usage ?? {
      account_day: { used: 12, limit: 200 },
      chat_hour: { used: 2, limit: 20 },
      agent_minute: { used: 0, limit: 6 },
      agent_hour: { used: 3, limit: 60 },
      kill: false,
    },
    transcribe: seed.transcribe ?? null,
    report: seed.report ?? null,
  };
  return { s, id, now, ms, streams: new Set() };
}

function emptyReport() {
  return {
    from: new Date(Date.now() - 86400_000).toISOString(),
    to: new Date().toISOString(),
    bucket: "hour",
    totals: { agents: 0, calls: 0, read: 0, sent: 0, reactions: 0, mark_read: 0, alerts: 0, denied: 0, quiet_refused: 0, queued: 0, transcriptions: 0, masked: 0 },
    buckets: [],
    agents: [],
    chats: [],
  };
}

export function startMock({ dist, seed, port = 0 }) {
  const st = createState(seed);
  const { s, id, now, ms, streams } = st;

  const emit = (event, data) => {
    for (const r of streams) r.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
  };

  const routes = {
    "GET /api/status": () => s.status,
    "GET /api/settings": () => s.settings,
    "PUT /api/settings": (b) => Object.assign(s.settings, b),
    "POST /api/risk-ack": () => ({ ok: true }),
    "POST /api/connect": () => ({ state: s.status.state }),
    "POST /api/kill": (b) => {
      s.status.kill = b.on;
      s.usage.kill = b.on;
      emit("audit", { id: Date.now(), ts: now(), actor: "kullanıcı", action: "kill_switch", target: "", result: "ok", detail: b.on ? "on" : "off" });
      return { on: b.on };
    },
    "GET /api/projects": () => s.projects,
    "POST /api/projects": (b) => {
      const p = { id: id("prj"), name: b.name, color: "", notes: b.notes ?? "", created_at: now(), archived: false, members: [] };
      s.projects.push(p);
      return p;
    },
    "GET /api/groups": () => s.groups,
    "POST /api/check-number": (b) => {
      const d = b.phone.replace(/[^\d+]/g, "");
      const name = s.numbers[d] ?? "";
      return { jid: `${d.replace("+", "")}@s.whatsapp.net`, pn: d, name };
    },
    "GET /api/agents": () => s.agents,
    "GET /api/connect-requests": () => s.requests,
    "GET /api/clients": () => ({ mcp_url: "http://127.0.0.1:47821/mcp", bridge_path: BRIDGE, clients: s.clients }),
    "GET /api/audit": () => s.audit,
    "GET /api/report": () => s.report ?? emptyReport(),
    "GET /api/report/notify": () => ({ enabled: false, time: "18:00" }),
    "GET /api/monitors": () => s.monitors,
    "GET /api/limits/usage": () => s.usage,
    "GET /api/extensions": () => [{ id: "transcribe", enabled: !!s.transcribe?.config.enabled, version: "1" }],
    "GET /api/extensions/transcribe": () => s.transcribe ?? {},
    "GET /api/privacy/masking": () => s.masking,
    "PUT /api/privacy/masking": (b) => {
      Object.assign(s.masking.config, b);
      return s.masking;
    },
    "GET /api/alerts/keywords": () => s.keywords,
    "PUT /api/alerts/keywords": (b) => {
      Object.assign(s.keywords.config, b);
      return s.keywords;
    },
    "GET /api/quiet-hours": () => s.quiet,
    "PUT /api/quiet-hours": (b) => {
      Object.assign(s.quiet.config, b);
      return s.quiet;
    },
    "GET /api/send-queue": () => s.queue,
  };

  const dynamic = [
    [/^POST \/api\/projects\/([^/]+)\/members$/, (m, b) => {
      const p = s.projects.find((x) => x.id === m[1]);
      let mem;
      if (b.kind === "group") {
        const g = s.groups.find((x) => x.jid === b.jid);
        mem = { kind: "group", jid: g.jid, pn: "", display_name: g.name, added_at: now() };
      } else {
        mem = { kind: "contact", jid: `${b.phone.replace(/\D/g, "")}@s.whatsapp.net`, pn: b.phone, display_name: b.name, added_at: now() };
      }
      p.members.push(mem);
      return mem;
    }],
    [/^POST \/api\/clients\/([^/]+)\/connect$/, (m) => {
      const c = s.clients.find((x) => x.id === m[1]);
      c.state = "connected";
      return { client: c, changed: true, backup: `${c.config_path}.pigeonhole-backup-20270111-101500` };
    }],
    [/^POST \/api\/connect-requests\/([^/]+)\/approve$/, (m, b) => {
      const r = s.requests.find((x) => x.id === m[1]);
      s.requests = s.requests.filter((x) => x !== r);
      const a = { id: id("agt"), name: b.name, can_write: b.can_write, created_at: now(), revoked_at: null, project_ids: b.project_ids, auth: r.kind, client: r.client_name, expires_at: b.expires_at };
      s.agents.push(a);
      emit("connect_requests", { requests: s.requests });
      emit("agents", {});
      return { agent: a };
    }],
  ];

  const server = http.createServer(async (req, res) => {
    const url = new URL(req.url, "http://x");
    if (url.pathname === "/api/events") {
      res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-store" });
      res.write(": hello\n\n");
      streams.add(res);
      req.on("close", () => streams.delete(res));
      return;
    }
    if (url.pathname.startsWith("/api/")) {
      let raw = "";
      for await (const c of req) raw += c;
      const body = raw ? JSON.parse(raw) : {};
      const key = `${req.method} ${url.pathname}`;
      let out;
      if (routes[key]) out = routes[key](body, url);
      else {
        const hit = dynamic.find(([re]) => re.test(key));
        if (hit) out = hit[1](key.match(hit[0]), body);
      }
      if (out === undefined) {
        console.error(`mock: no route for ${key}`);
        res.writeHead(404, { "Content-Type": "application/json" });
        return res.end('{"error":"not mocked"}');
      }
      res.writeHead(200, { "Content-Type": "application/json" });
      return res.end(JSON.stringify(out));
    }
    const file = path.join(dist, url.pathname === "/" ? "index.html" : decodeURIComponent(url.pathname));
    if (!file.startsWith(dist)) return res.writeHead(403).end();
    try {
      const buf = await readFile(file);
      res.writeHead(200, { "Content-Type": TYPES[path.extname(file)] ?? "application/octet-stream" });
      res.end(buf);
    } catch {
      res.writeHead(404).end();
    }
  });

  return new Promise((resolve) => {
    server.listen(port, "127.0.0.1", () => {
      const p = server.address().port;
      resolve({
        port: p,
        origin: `http://127.0.0.1:${p}`,
        state: s,
        emit,
        /** An agent asks to connect: the approval card appears. */
        request(r) {
          const q = { id: id("req"), kind: "oauth", code: "K7P-Q2M", created_at: now(), expires_at: new Date(ms() + 10 * 60_000).toISOString(), process: null, ...r };
          s.requests.push(q);
          emit("connect_requests", { requests: s.requests });
          return q;
        },
        close: () => {
          for (const r of streams) r.end();
          server.closeAllConnections?.();
          return new Promise((r) => server.close(r));
        },
      });
    });
  });
}

/** Runs in the page before the app: answers the Tauri commands the frontend calls. */
export function tauriStub({ port, lang, theme }) {
  localStorage.setItem("pigeonhole.onboarding", "done");
  localStorage.setItem("pigeonhole.prefs", JSON.stringify({ locale: lang, theme }));
  let n = 0;
  window.__TAURI_INTERNALS__ = {
    transformCallback: () => ++n,
    unregisterCallback() {},
    metadata: { currentWindow: { label: "main" }, currentWebview: { label: "main", windowLabel: "main" } },
    async invoke(cmd) {
      if (cmd === "control_info") return { port, token: "demo", mcp_port: 47821, bridge_path: "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed" };
      if (cmd === "shell_state") return { ready: true, already_running: false };
      if (cmd === "notification_permission") return "unknown";
      return null;
    },
  };
}
