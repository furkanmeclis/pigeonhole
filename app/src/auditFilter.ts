// Opening the Activity log already filtered (from the Report page): the filter is handed over
// once, when the Activity page mounts.

export type AuditPrefilter = { actor?: string; action?: string; target?: string };

let pending: AuditPrefilter | null = null;

export function setAuditPrefilter(f: AuditPrefilter): void {
  pending = f;
}

export function takeAuditPrefilter(): AuditPrefilter {
  const f = pending ?? {};
  pending = null;
  return f;
}
