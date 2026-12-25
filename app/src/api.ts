// Control API client for the Pigeonhole window.
//
// The webview talks to the sidecar's control API directly (http://127.0.0.1:<port>/api) with the
// per-launch X-Control-Token header. Port and token come from the Rust command `control_info`.
// SSE streams are read with fetch() because EventSource cannot send headers. The token is
// never logged.

import { invoke } from "@tauri-apps/api/core";

// ---------------------------------------------------------------------------
// types (mirror sidecar/internal/control/api.go)

export type WaState = "connected" | "connecting" | "waiting_qr" | "disconnected" | "logged_out";

/**
 * Screenshot builds (`VITE_DEMO=1 pnpm tauri build --debug`) fake a linked account and a QR
 * placeholder so README images never involve a real WhatsApp session. Release builds never set it.
 */
export const DEMO = import.meta.env.VITE_DEMO === "1";

/**
 * Appears in the bundle only when DEMO is on (it sits behind DEMO checks that the minifier
 * removes otherwise). The release workflow fails if any built asset contains it.
 */
export const DEMO_MARKER = "pigeonhole-demo-build";

/** The token every demo agent shows: clearly fake, so screenshots never carry a real one. */
export const DEMO_TOKEN = DEMO ? `wag_DEMO_not_a_real_token_0000000000000000` : "";

export interface Status {
  /** Quiet hours now (missing on an older sidecar). */
  quiet?: QuietState;
  state: WaState;
  phone: string;
  connected_since: string | null;
  monitors: number;
  held: number;
  dropped: number;
  kill: boolean;
  version: string;
  risk_ack: boolean;
  mcp_port: number;
}

export type Member = {
  kind: "contact" | "group";
  jid: string;
  pn: string;
  display_name: string;
  /** WhatsApp username without "@" ("" if added by number). pn is "" when the number is hidden. */
  username: string;
  added_at: string;
};

export interface Project {
  id: string;
  name: string;
  color: string;
  notes: string;
  created_at: string;
  archived: boolean;
  members: Member[];
}

export interface Group {
  jid: string;
  name: string;
  participants: number;
}

export interface CheckedContact {
  jid: string;
  pn: string;
  name: string;
  /** Set when the contact was looked up by username. */
  username?: string;
}

export type Agent = {
  id: string;
  name: string;
  can_write: boolean;
  created_at: string;
  revoked_at: string | null;
  project_ids: string[];
  /** How it was connected: manual token, OAuth approval or the stdio bridge's device flow. */
  auth?: "manual" | "oauth" | "device";
  /** The name the client reported when it asked to connect (untrusted: render as text). */
  client?: string;
  /** When access ends (null = no limit); once it passes the agent is revoked. */
  expires_at?: string | null;
};

/** A pending agent connection, waiting for the owner (sidecar internal/oauth View). */
export type ConnectRequest = {
  id: string;
  kind: "oauth" | "device";
  /** Reported by the client: untrusted, render as plain text only. */
  client_name: string;
  /** Short code the client's page or terminal shows too, e.g. "K7P-Q2M". */
  code: string;
  created_at: string;
  expires_at: string;
  /** The local program behind the request, identified by the OS (null if unknown). Display only. */
  process: RequestProcess | null;
};

/**
 * How the peer's code signature is anchored (sidecar peerproc.Trust). developer_id and
 * apple_system come from macOS, verified_publisher and os_system from Windows (Authenticode).
 */
export type ProcessTrust =
  | "developer_id"
  | "apple_system"
  | "verified_publisher"
  | "os_system"
  | "untrusted_signature"
  | "unsigned"
  | "unknown";

export type RequestProcess = {
  pid?: number;
  /** Executable path; always shown. */
  path?: string;
  /** Enclosing .app bundle, e.g. /Applications/Claude.app. */
  app?: string;
  trust: ProcessTrust;
  /** Leaf certificate summary; set only for developer_id and verified_publisher. */
  signer?: string;
  /** Verified team; set only for developer_id. */
  team_id?: string;
  /** A shell, interpreter or network tool: runs whatever script it is given. */
  generic_tool?: boolean;
};

export type AuditEntry = {
  id: number;
  ts: string;
  actor: string;
  action: string;
  target: string;
  result: string;
  detail: string;
};

export type MonitorInfo = {
  id: string;
  agent_id: string;
  project_id: string;
  opened_at: string;
  last_active: string;
  buffered: number;
};

/** One send window's fill; `key` names the busiest agent id or chat JID. */
export type LimitWindow = { used: number; limit: number; key?: string };

export interface LimitsUsage {
  account_day: LimitWindow;
  chat_hour: LimitWindow;
  agent_minute: LimitWindow;
  agent_hour: LimitWindow;
  kill: boolean;
}

export type UiLocale = "system" | "en" | "tr";
export type UiTheme = "system" | "light" | "dark";

export interface Settings {
  limits_agent_per_min: number;
  limits_agent_per_hour: number;
  limits_chat_per_hour: number;
  limits_account_per_day: number;
  retention_messages_days: number;
  retention_audit_days: number;
  /** While the kill switch is on, agents may not read either (default off). */
  kill_blocks_reading: boolean;
  /** The app posts system notifications (opt-in, default off). */
  system_notifications: boolean;
  ui_locale: UiLocale;
  ui_theme: UiTheme;
}

// Extensions (sidecar internal/ext, internal/control/extensions.go)

export interface ExtInfo {
  id: string;
  enabled: boolean;
  version: string;
}

export interface TranscribeConfig {
  enabled: boolean;
  /** Project ids; null or empty = all projects. */
  projects: string[] | null;
  /** "auto" or a 2-3 letter language code. */
  language: string;
  max_seconds: number;
  /** Catalog model id or "custom". */
  model: string;
  model_path: string;
  /** "" = found automatically. */
  whisper_path: string;
  ffmpeg_path: string;
  concurrency: number;
  video: boolean;
  keyframes: boolean;
  keyframe_every_s: number;
}

export interface ToolInfo {
  name: string;
  path: string;
  version: string;
  found: boolean;
}

export interface Discovery {
  whisper: ToolInfo;
  ffmpeg: ToolInfo;
  brew: boolean;
  /** Windows: where to download whisper-cli when it is missing (no package manager has it). */
  whisper_url?: string;
  /** Empty when both tools were found. */
  install_command: string;
}

export interface ModelRow {
  id: string;
  size: number;
  speed: string;
  quality: string;
  present: boolean;
  recommended: boolean;
}

export interface DownloadState {
  id: string;
  done: number;
  total: number;
  status: "running" | "done" | "failed" | "cancelled";
  error?: string;
}

export interface TranscribeState {
  config: TranscribeConfig;
  discovery: Discovery;
  models: ModelRow[];
  ram_bytes: number;
  jobs: { running: number; queued: number };
  download: DownloadState | null;
}

export type MaskingCategory = "iban" | "tckn" | "card" | "phone" | "email";

export interface MaskingConfig {
  enabled: boolean;
  /** Project ids; null or empty = all projects. */
  projects: string[] | null;
  categories: string[];
}

/** GET/PUT /api/privacy/masking and the SSE `privacy` event. */
export interface MaskingState {
  config: MaskingConfig;
  /** Every category, in display order. */
  categories: string[];
}

export type KeywordMode = "word" | "contains";

export interface KeywordWord {
  /** Assigned by the sidecar; omit for a new word. */
  id?: string;
  text: string;
  mode: KeywordMode;
  /** Project ids; empty = all projects. */
  projects: string[];
}

export interface KeywordsConfig {
  enabled: boolean;
  notify: boolean;
  words: KeywordWord[];
}

/** GET/PUT /api/alerts/keywords and the SSE `alerts` event. */
export interface KeywordsState {
  config: KeywordsConfig;
  max_words: number;
}

export type QuietMode = "allow" | "block";

/** One span of a day, "HH:MM"–"HH:MM"; an end before the start runs past midnight. */
export interface QuietRange {
  from: string;
  to: string;
}

export interface QuietConfig {
  enabled: boolean;
  /** allow: agents may send only inside the ranges; block: never inside them. */
  mode: QuietMode;
  /** While sending is closed, queue sends instead of refusing them. */
  queue: boolean;
  /** Ranges per weekday, Monday first (7 entries). */
  days: QuietRange[][];
}

/** Quiet hours at one moment (sidecar quiet.State). */
export interface QuietState {
  enabled: boolean;
  mode: QuietMode;
  queue: boolean;
  /** Agents may send now. */
  open: boolean;
  /** When `open` next changes (null if never). */
  until: string | null;
  /** The stored setting could not be read: sending stays closed. */
  broken?: boolean;
}

/** GET/PUT /api/quiet-hours and the SSE `quiet` event. */
export interface QuietHoursState {
  config: QuietConfig;
  state: QuietState;
  max_ranges: number;
  /** Queued sends waiting. */
  pending: number;
}

/** A send held back by quiet hours (GET /api/send-queue). Never its content. */
export type QueuedSend = {
  id: string;
  agent_id: string;
  agent: string;
  tool: "send_message" | "send_reaction" | "send_media" | "mark_read";
  chat: string;
  size: number;
  created_at: string;
  expires_at: string;
};

/** GET /api/report: counts from the audit log only (sidecar internal/report). */
export type ReportRangeName = "today" | "yesterday" | "7d" | "custom";
export type ReportTotals = {
  agents: number;
  calls: number;
  read: number;
  sent: number;
  reactions: number;
  mark_read: number;
  alerts: number;
  denied: number;
  quiet_refused: number;
  queued: number;
  transcriptions: number;
  masked: number;
};
export type ReportBucket = { start: string; read: number; sent: number; reactions: number; alerts: number; denied: number };
export type ReportAgent = { name: string; calls: number; read: number; sent: number; reactions: number; denied: number; masked: number; last: string; series: number[] };
export type ReportChat = { chat: string; read: number; sent: number; reactions: number; alerts: number; calls: number; last: string };
export type Report = {
  from: string;
  to: string;
  bucket: "hour" | "day";
  totals: ReportTotals;
  buckets: ReportBucket[];
  agents: ReportAgent[];
  chats: ReportChat[];
};
export type ReportNotify = { enabled: boolean; time: string };

export type TranscribeTest = { ok: true; text: string; languages: string[]; ms: number } | { ok: false; error: string };

// ---------------------------------------------------------------------------
// AI clients (one-click setup)

export type ClientState = "not_installed" | "ready" | "connected" | "outdated" | "conflict" | "error";

/** An AI client found (or not) on this computer, from GET /api/clients. */
export interface AIClient {
  id: string;
  name: string;
  installed: boolean;
  config_path: string;
  transport: "http" | "stdio";
  state: ClientState;
  /** URL or command of an outdated or conflicting "pigeonhole" entry. */
  existing?: string;
  error?: string;
}

export interface ClientsView {
  mcp_url: string;
  bridge_path: string;
  clients: AIClient[];
}

export interface ClientResult {
  client: AIClient;
  changed: boolean;
  backup?: string;
}

/** Audit actor the sidecar records for the owner's own actions. */
export const USER_ACTOR = "kullanıcı";

// ---------------------------------------------------------------------------
// connection info

export interface ControlInfo {
  port: number;
  token: string;
  mcp_port: number;
  bridge_path: string;
}

let infoPromise: Promise<ControlInfo> | null = null;

const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

/** Port/token from Rust. Retries while the sidecar is starting. Cached until reset. */
export function controlInfo(): Promise<ControlInfo> {
  if (!infoPromise) {
    infoPromise = (async () => {
      let delay = 250;
      for (;;) {
        try {
          return await invoke<ControlInfo>("control_info");
        } catch {
          await sleep(delay);
          delay = Math.min(delay * 2, 3000);
        }
      }
    })();
  }
  return infoPromise;
}

/** Forget the cached port/token (the sidecar may have restarted on another port). */
export function resetControlInfo(): void {
  infoPromise = null;
}

// ---------------------------------------------------------------------------
// errors

/** An HTTP error from the control API; `message` is the server's error text. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    message: string,
    /** The decoded JSON error body, when there was one (e.g. a 409's `missing` list). */
    readonly body?: unknown,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

// ---------------------------------------------------------------------------
// requests

async function request<T>(method: string, path: string, body?: unknown, retried = false): Promise<T> {
  const info = await controlInfo();
  let resp: Response;
  try {
    resp = await fetch(`http://127.0.0.1:${info.port}${path}`, {
      method,
      headers: {
        "X-Control-Token": info.token,
        ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
      },
      body: body !== undefined ? JSON.stringify(body) : undefined,
      cache: "no-store",
    });
  } catch (e) {
    // Network failure: the sidecar may have restarted on a new port. Re-ask Rust once.
    resetControlInfo();
    if (!retried) return request<T>(method, path, body, true);
    throw e;
  }
  if (resp.status === 401 && !retried) {
    resetControlInfo();
    return request<T>(method, path, body, true);
  }
  return parseResponse<T>(resp.status, resp.ok, resp.statusText, await resp.text());
}

/**
 * Decodes a control API reply. A body that is not JSON (a proxy page, a panic message) becomes
 * an ApiError carrying the status and the start of the text instead of a SyntaxError.
 */
export function parseResponse<T>(status: number, ok: boolean, statusText: string, text: string): T {
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      const snippet = text.trim().slice(0, 120);
      throw new ApiError(status, `HTTP ${status}${snippet ? `: ${snippet}` : ""}`);
    }
  }
  if (!ok) {
    const err = data && typeof data === "object" && typeof (data as { error?: unknown }).error === "string" ? (data as { error: string }).error : "";
    throw new ApiError(status, err || statusText || `HTTP ${status}`, data ?? undefined);
  }
  return data as T;
}

const enc = encodeURIComponent;

export const api = {
  status: async () => {
    const s = await request<Status>("GET", "/api/status");
    // Screenshot builds show a linked account without pairing a real one.
    return DEMO
      ? { ...s, state: "connected" as const, phone: "+90 555 000 00 00", connected_since: new Date(Date.now() - 5 * 3600_000).toISOString() }
      : s;
  },
  connect: () => request<{ state: WaState }>("POST", "/api/connect"),
  logout: () => request<{ ok: boolean }>("POST", "/api/logout"),
  riskAck: () => request<{ ok: boolean }>("POST", "/api/risk-ack"),
  kill: (on: boolean) => request<{ on: boolean }>("POST", "/api/kill", { on }),

  projects: () => request<Project[]>("GET", "/api/projects"),
  createProject: (name: string, notes = "") => request<Project>("POST", "/api/projects", { name, color: "", notes }),
  archiveProject: (id: string) => request<{ ok: boolean }>("POST", `/api/projects/${enc(id)}/archive`),
  unarchiveProject: (id: string) => request<{ ok: boolean }>("POST", `/api/projects/${enc(id)}/unarchive`),
  addContact: (projectId: string, phone: string, name: string) =>
    request<Member>("POST", `/api/projects/${enc(projectId)}/members`, { kind: "contact", phone, name }),
  addContactByUsername: (projectId: string, username: string, key: string, name: string) =>
    request<Member>("POST", `/api/projects/${enc(projectId)}/members`, { kind: "contact", username, key, name }),
  addGroup: (projectId: string, jid: string) =>
    request<Member>("POST", `/api/projects/${enc(projectId)}/members`, { kind: "group", jid }),
  removeMember: (projectId: string, jid: string) =>
    request<{ orphaned_deleted: boolean }>("DELETE", `/api/projects/${enc(projectId)}/members/${enc(jid)}`),
  groups: () => request<Group[]>("GET", "/api/groups"),
  checkNumber: (phone: string) => request<CheckedContact>("POST", "/api/check-number", { phone }),
  checkUsername: (username: string, key: string) => request<CheckedContact>("POST", "/api/check-username", { username, key }),

  agents: () => request<Agent[]>("GET", "/api/agents"),
  createAgent: (name: string, projectIds: string[], canWrite: boolean, expiresAt: string | null = null) =>
    request<{ agent: Agent; token: string }>("POST", "/api/agents", {
      name,
      project_ids: projectIds,
      can_write: canWrite,
      expires_at: expiresAt,
    }),
  setAgentExpiry: (id: string, expiresAt: string | null) => request<Agent>("PUT", `/api/agents/${enc(id)}/expiry`, { expires_at: expiresAt }),
  setAgentProjects: (id: string, projectIds: string[]) => request<Agent>("PUT", `/api/agents/${enc(id)}/projects`, { project_ids: projectIds }),
  revokeAgent: (id: string) => request<{ ok: boolean }>("POST", `/api/agents/${enc(id)}/revoke`),
  connectRequests: () => request<ConnectRequest[]>("GET", "/api/connect-requests"),
  approveConnect: (id: string, name: string, projectIds: string[], canWrite: boolean, expiresAt: string | null = null) =>
    request<{ agent: Agent }>("POST", `/api/connect-requests/${enc(id)}/approve`, {
      name,
      project_ids: projectIds,
      can_write: canWrite,
      expires_at: expiresAt,
    }),
  denyConnect: (id: string) => request<{ ok: boolean }>("POST", `/api/connect-requests/${enc(id)}/deny`),
  clients: () => request<ClientsView>("GET", "/api/clients"),
  connectClient: (id: string, replace = false) => request<ClientResult>("POST", `/api/clients/${enc(id)}/connect`, { replace }),
  disconnectClient: (id: string) => request<ClientResult>("POST", `/api/clients/${enc(id)}/disconnect`),

  audit: (f: { actor?: string; action?: string; target?: string; before?: string; limit?: number } = {}) => {
    const q = new URLSearchParams();
    if (f.actor) q.set("actor", f.actor);
    if (f.action) q.set("action", f.action);
    if (f.target) q.set("target", f.target);
    if (f.before) q.set("before", f.before);
    if (f.limit) q.set("limit", String(f.limit));
    const qs = q.toString();
    return request<AuditEntry[]>("GET", `/api/audit${qs ? `?${qs}` : ""}`);
  },
  report: (range: ReportRangeName, from = "", to = "") => {
    const q = new URLSearchParams({ range });
    if (range === "custom") {
      q.set("from", from);
      q.set("to", to);
    }
    return request<Report>("GET", `/api/report?${q.toString()}`);
  },
  reportNotify: () => request<ReportNotify>("GET", "/api/report/notify"),
  putReportNotify: (v: ReportNotify) => request<ReportNotify>("PUT", "/api/report/notify", v),
  monitors: () => request<MonitorInfo[]>("GET", "/api/monitors"),
  limitsUsage: () => request<LimitsUsage>("GET", "/api/limits/usage"),
  settings: () => request<Settings>("GET", "/api/settings"),
  putSettings: (s: Partial<Settings>) => request<Settings>("PUT", "/api/settings", s),

  extensions: () => request<ExtInfo[]>("GET", "/api/extensions"),
  transcribe: () => request<TranscribeState>("GET", "/api/extensions/transcribe"),
  putTranscribe: (p: Partial<TranscribeConfig>) => request<TranscribeState>("PUT", "/api/extensions/transcribe", p),
  downloadModel: (id: string) => request<{ id: string; status: string }>("POST", `/api/extensions/transcribe/models/${enc(id)}/download`),
  cancelDownload: (id: string) => request<{ ok: boolean }>("DELETE", `/api/extensions/transcribe/models/${enc(id)}/download`),
  masking: () => request<MaskingState>("GET", "/api/privacy/masking"),
  putMasking: (p: Partial<MaskingConfig>) => request<MaskingState>("PUT", "/api/privacy/masking", p),
  keywords: () => request<KeywordsState>("GET", "/api/alerts/keywords"),
  putKeywords: (p: Partial<KeywordsConfig>) => request<KeywordsState>("PUT", "/api/alerts/keywords", p),
  quietHours: () => request<QuietHoursState>("GET", "/api/quiet-hours"),
  putQuietHours: (p: Partial<QuietConfig>) => request<QuietHoursState>("PUT", "/api/quiet-hours", p),
  sendQueue: () => request<QueuedSend[]>("GET", "/api/send-queue"),
  cancelQueued: (id: string) => request<{ ok: boolean }>("POST", `/api/send-queue/${enc(id)}/cancel`),
  testTranscribe: () => request<TranscribeTest>("POST", "/api/extensions/transcribe/test"),
};

// ---------------------------------------------------------------------------
// SSE

export interface SseEvent {
  event: string;
  data: string;
}

/** Incremental text/event-stream parser: `event` and `data` fields; comments are ignored. */
export class SseParser {
  private buf = "";
  private event = "";
  private data: string[] = [];

  push(chunk: string): SseEvent[] {
    this.buf += chunk;
    const out: SseEvent[] = [];
    for (;;) {
      const i = this.buf.indexOf("\n");
      if (i < 0) break;
      let line = this.buf.slice(0, i);
      this.buf = this.buf.slice(i + 1);
      if (line.endsWith("\r")) line = line.slice(0, -1);
      if (line === "") {
        if (this.data.length > 0) {
          out.push({ event: this.event || "message", data: this.data.join("\n") });
        }
        this.event = "";
        this.data = [];
        continue;
      }
      if (line.startsWith(":")) continue; // comment / heartbeat
      const c = line.indexOf(":");
      const field = c < 0 ? line : line.slice(0, c);
      let value = c < 0 ? "" : line.slice(c + 1);
      if (value.startsWith(" ")) value = value.slice(1);
      if (field === "event") this.event = value;
      else if (field === "data") this.data.push(value);
    }
    return out;
  }
}

/** Reconnect delays: 1, 2, 4, 8, 16, then 30 s. */
export function backoffDelay(attempt: number): number {
  return Math.min(1000 * 2 ** attempt, 30000);
}

/** Heartbeats arrive every 15 s; a stream silent for this long is treated as dead. */
const STREAM_IDLE_MS = 45000;

export interface StreamHandlers {
  onEvent: (ev: SseEvent) => void;
  /** Called when the stream (re)connects. */
  onOpen?: () => void;
  /** Called when the stream drops; it reconnects with backoff until closed. */
  onDrop?: () => void;
  /** Called when the server ends the stream normally; return true to reconnect. */
  onEnd?: () => boolean;
}

/**
 * Follows an SSE endpoint until the returned function is called. Reconnects with backoff;
 * a network failure re-asks Rust for the port and token (the sidecar may have restarted).
 */
export function stream(path: string, h: StreamHandlers): () => void {
  // One controller per connection: a dropped stream must give its connection back. WebKit opens
  // at most 6 to the sidecar for all windows together; once they are used up, every request waits.
  let conn = new AbortController();
  let closed = false;
  (async () => {
    let attempt = 0;
    while (!closed) {
      let ended = false;
      conn = new AbortController();
      try {
        const info = await controlInfo();
        const resp = await fetch(`http://127.0.0.1:${info.port}${path}`, {
          headers: { "X-Control-Token": info.token, Accept: "text/event-stream" },
          signal: conn.signal,
          cache: "no-store",
        });
        if (!resp.ok || !resp.body) throw new ApiError(resp.status, resp.statusText);
        attempt = 0;
        h.onOpen?.();
        const reader = resp.body.getReader();
        const dec = new TextDecoder();
        const parser = new SseParser();
        for (;;) {
          let timer: ReturnType<typeof setTimeout> | undefined;
          const idle = new Promise<never>((_, rej) => {
            timer = setTimeout(() => rej(new Error("idle")), STREAM_IDLE_MS);
          });
          let r: ReadableStreamReadResult<Uint8Array>;
          try {
            r = await Promise.race([reader.read(), idle]);
          } finally {
            clearTimeout(timer);
          }
          if (r.done) {
            ended = true;
            break;
          }
          for (const ev of parser.push(dec.decode(r.value, { stream: true }))) h.onEvent(ev);
        }
        reader.cancel().catch(() => {});
      } catch {
        conn.abort();
        if (closed) return;
        resetControlInfo();
        h.onDrop?.();
      }
      if (closed) return;
      if (ended && !(h.onEnd?.() ?? true)) return;
      await sleep(backoffDelay(attempt++));
    }
  })();
  return () => {
    closed = true;
    conn.abort();
  };
}
