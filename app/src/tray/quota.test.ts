import { describe, expect, it } from "vitest";

import type { Agent, AuditEntry, MonitorInfo, Project } from "../api";
import { activeAgents, prependRecent, quotaLevel, quotaShare, quotaVariant } from "./quota";

describe("quota", () => {
  it("computes the share and level of a window", () => {
    expect(quotaShare({ used: 37, limit: 200 })).toBeCloseTo(0.185);
    expect(quotaShare({ used: 5, limit: 0 })).toBe(0);
    expect(quotaShare({ used: 250, limit: 200 })).toBe(1);
    expect(quotaLevel({ used: 0, limit: 6 })).toBe("ok");
    expect(quotaLevel({ used: 4, limit: 6 })).toBe("ok");
    expect(quotaLevel({ used: 5, limit: 6 })).toBe("warn");
    expect(quotaLevel({ used: 6, limit: 6 })).toBe("full");
    expect(quotaLevel({ used: 0, limit: 0 })).toBe("ok");
    expect(quotaVariant("ok")).toBe("accent");
    expect(quotaVariant("warn")).toBe("warning");
    expect(quotaVariant("full")).toBe("error");
  });
});

const agent = (id: string, name: string): Agent => ({ id, name, can_write: true, created_at: "", revoked_at: null, project_ids: [] });
const project = (id: string, name: string): Project => ({ id, name, color: "", notes: "", created_at: "", archived: false, members: [] });
const mon = (id: string, agent_id: string, project_id: string): MonitorInfo => ({ id, agent_id, project_id, opened_at: "", last_active: "", buffered: 0 });

describe("activeAgents", () => {
  it("groups monitors by agent with names", () => {
    const got = activeAgents(
      [mon("m1", "a2", "p1"), mon("m2", "a1", "p2"), mon("m3", "a2", "p2"), mon("m4", "a2", "p1"), mon("m5", "gone", "p9")],
      [agent("a1", "codex"), agent("a2", "claude-code")],
      [project("p1", "Acme Bakery"), project("p2", "Northwind")],
    );
    expect(got).toEqual([
      { agent: "claude-code", projects: ["Acme Bakery", "Northwind"], monitors: 3 },
      { agent: "codex", projects: ["Northwind"], monitors: 1 },
      { agent: "gone", projects: ["p9"], monitors: 1 },
    ]);
    expect(activeAgents([], [], [])).toEqual([]);
  });
});

describe("prependRecent", () => {
  const row = (id: number): AuditEntry => ({ id, ts: "", actor: "a", action: "x", target: "", result: "ok", detail: "" });
  it("adds new rows on top and caps the list", () => {
    const rows = [row(3), row(2), row(1)];
    expect(prependRecent(rows, row(4), 3).map((r) => r.id)).toEqual([4, 3, 2]);
    expect(prependRecent(rows, row(2), 3)).toBe(rows);
    expect(prependRecent([], row(1), 8).map((r) => r.id)).toEqual([1]);
  });
});
