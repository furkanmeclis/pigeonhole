// Pure helpers for the menu-bar popover (tested in quota.test.ts).

import type { Agent, AuditEntry, LimitWindow, MonitorInfo, Project } from "../api";

export type QuotaLevel = "ok" | "warn" | "full";

/** Share of a window in use, 0..1 (a window without a cap counts as empty). */
export function quotaShare(w: LimitWindow): number {
  if (w.limit <= 0) return 0;
  return Math.min(1, Math.max(0, w.used / w.limit));
}

/** "full" at the cap, "warn" from 80 %, else "ok". */
export function quotaLevel(w: LimitWindow): QuotaLevel {
  if (w.limit > 0 && w.used >= w.limit) return "full";
  return quotaShare(w) >= 0.8 ? "warn" : "ok";
}

export function quotaVariant(l: QuotaLevel): "accent" | "warning" | "error" {
  return l === "full" ? "error" : l === "warn" ? "warning" : "accent";
}

export interface ActiveAgent {
  agent: string;
  projects: string[];
  monitors: number;
}

/**
 * Open monitors grouped by agent, with agent and project names (ids when unknown), sorted by
 * agent name. A project an agent watches twice is listed once.
 */
export function activeAgents(monitors: MonitorInfo[], agents: Agent[], projects: Project[]): ActiveAgent[] {
  const agentName = new Map(agents.map((a) => [a.id, a.name]));
  const projectName = new Map(projects.map((p) => [p.id, p.name]));
  const byAgent = new Map<string, ActiveAgent>();
  for (const m of monitors) {
    const name = agentName.get(m.agent_id) ?? m.agent_id;
    let a = byAgent.get(m.agent_id);
    if (!a) {
      a = { agent: name, projects: [], monitors: 0 };
      byAgent.set(m.agent_id, a);
    }
    a.monitors++;
    const p = projectName.get(m.project_id) ?? m.project_id;
    if (!a.projects.includes(p)) a.projects.push(p);
  }
  return [...byAgent.values()].sort((x, y) => x.agent.localeCompare(y.agent));
}

/** Adds a live audit row on top, ignoring one already shown, and keeps at most `max`. */
export function prependRecent(rows: AuditEntry[], e: AuditEntry, max: number): AuditEntry[] {
  if (rows.some((r) => r.id === e.id)) return rows;
  return [e, ...rows].slice(0, max);
}
