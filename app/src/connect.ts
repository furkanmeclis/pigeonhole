// Agent connection by approval: the pending requests (shared by the main window and the
// menu-bar popover) and the per-client setup the owner copies into the agent.
//
// Pending requests come from GET /api/connect-requests and the `connect_requests` SSE event,
// which carries the full list on every change (and on each (re)connect).

import { useEffect, useState } from "react";

import type { TFunction } from "i18next";

import { api, type ConnectRequest, type RequestProcess, type SseEvent } from "./api";
import { payload, subscribe } from "./events";

/** The pending list carried by a `connect_requests` event; undefined for other events. */
export function requestsFromEvent(ev: SseEvent): ConnectRequest[] | undefined {
  if (ev.event !== "connect_requests") return undefined;
  const p = payload<{ requests?: unknown }>(ev);
  return Array.isArray(p?.requests) ? (p.requests as ConnectRequest[]) : undefined;
}

type Listener = (rs: ConnectRequest[]) => void;

/**
 * Keeps the pending list in step with the sidecar. `load` and `events` are injectable for
 * tests; the app uses the control API and the shared event stream.
 */
export class ConnectRequests {
  private list: ConnectRequest[] = [];
  private listeners = new Set<Listener>();
  private unsub: (() => void) | null = null;

  constructor(
    private readonly load: () => Promise<ConnectRequest[]> = api.connectRequests,
    private readonly events: (fn: (ev: SseEvent) => void) => () => void = subscribe,
  ) {}

  get current(): ConnectRequest[] {
    return this.list;
  }

  private set(rs: ConnectRequest[]) {
    this.list = rs;
    for (const l of [...this.listeners]) l(rs);
  }

  async refresh(): Promise<void> {
    try {
      this.set(await this.load());
    } catch {
      // keep the last list; the next `open` event retries
    }
  }

  watch(fn: Listener): () => void {
    this.listeners.add(fn);
    if (!this.unsub) {
      this.unsub = this.events((ev) => {
        if (ev.event === "open") void this.refresh();
        const rs = requestsFromEvent(ev);
        if (rs) this.set(rs);
      });
      void this.refresh();
    }
    return () => {
      this.listeners.delete(fn);
    };
  }

  /** Drops a request locally right after the owner answered it (the event follows). */
  forget(id: string): void {
    this.set(this.list.filter((r) => r.id !== id));
  }
}

let shared: ConnectRequests | null = null;

/** The window's pending connection requests, live. */
export function useConnectRequests(): ConnectRequest[] {
  if (!shared) shared = new ConnectRequests();
  const store = shared;
  const [rs, setRs] = useState<ConnectRequest[]>(store.current);
  useEffect(() => store.watch(setRs), [store]);
  return rs;
}

export function forgetRequest(id: string): void {
  shared?.forget(id);
}

/** Approve with the owner's choices, then drop it from the list. */
export async function approveRequest(id: string, name: string, projectIds: string[], canWrite: boolean): Promise<void> {
  await api.approveConnect(id, name, projectIds, canWrite);
  forgetRequest(id);
}

export async function denyRequest(id: string): Promise<void> {
  await api.denyConnect(id);
  forgetRequest(id);
}

/** A suggested agent name from the reported client name ("Claude Code" -> "claude-code"). */
export function suggestName(clientName: string): string {
  const s = clientName
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/ı/g, "i") // Turkish dotless i has no decomposition
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 40);
  return s || "agent";
}

// ---------------------------------------------------------------------------
// client setup

export type ClientKind = "claude-code" | "codex" | "opencode" | "claude-desktop" | "other";

export const CLIENTS: { kind: ClientKind; label: string }[] = [
  { kind: "claude-code", label: "Claude Code" },
  { kind: "codex", label: "Codex" },
  { kind: "opencode", label: "OpenCode" },
  { kind: "claude-desktop", label: "Claude Desktop" },
  { kind: "other", label: "" }, // localized: agents.connect.other
];

/** The server name every client registers Pigeonhole under. */
export const SERVER_NAME = "pigeonhole";

/**
 * What to run or paste for each client. Commands follow each client's documentation
 * (checked 22.12.2026):
 * - Claude Code: `claude mcp add --transport http …`, then sign in with /mcp.
 * - Codex CLI: `codex mcp add <name> --url …`, then `codex mcp login <name>`.
 * - OpenCode: `opencode mcp add <name> --url …`, then `opencode mcp auth <name>`.
 * - Claude Desktop: custom connectors connect from Anthropic's cloud and cannot reach this
 *   Mac, so it runs the stdio bridge from claude_desktop_config.json; the bridge asks for
 *   approval itself.
 */
export function clientSetup(kind: ClientKind, mcpUrl: string, bridgePath: string): { commands: string[]; config?: string } {
  switch (kind) {
    case "claude-code":
      return { commands: [`claude mcp add --transport http --scope user ${SERVER_NAME} ${mcpUrl}`] };
    case "codex":
      return { commands: [`codex mcp add ${SERVER_NAME} --url ${mcpUrl}`, `codex mcp login ${SERVER_NAME}`] };
    case "opencode":
      return { commands: [`opencode mcp add ${SERVER_NAME} --url ${mcpUrl} --global`, `opencode mcp auth ${SERVER_NAME}`] };
    case "claude-desktop":
      return {
        commands: [],
        config: JSON.stringify({ mcpServers: { [SERVER_NAME]: { command: bridgePath, args: ["mcp-stdio", "--client-name", "Claude Desktop"] } } }, null, 2),
      };
    case "other":
      return { commands: [] };
  }
}

/**
 * "Process: /Applications/Claude.app (signed by Developer ID Application: …)". Untrusted
 * display text: the OS names the program, but any program the user runs can ask.
 */
export function processText(p: RequestProcess | null | undefined, t: TFunction): string {
  if (!p || (!p.path && !p.app)) return t("connect.request.unknownProcess");
  const where = p.app || p.path || "";
  const who = p.signed && p.signer ? t("connect.request.signedBy", { signer: p.signer }) : t("connect.request.unsigned");
  return t("connect.request.process", { path: where, signer: who });
}
