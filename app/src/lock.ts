// Why the app is locked: the release feed requires a newer version, or a newer version upgraded
// the data. The shell decides (updater.rs, sidecar.rs); the windows only show the way out.

import type { UpdateState } from "./updates";
import type { Lang } from "./theme";

export type LockView =
  /** `minimum`: the oldest version that may still run; `reason`: the maintainer's text. */
  | { kind: "required"; minimum: string; reason: string }
  /** `version`: the one that last used the data, if known. */
  | { kind: "newerData"; version: string | null };

export function lockView(s: UpdateState | null, lang: Lang): LockView | null {
  if (s?.required) {
    const { en, tr } = s.required.reason;
    return { kind: "required", minimum: s.required.minimum_version, reason: (lang === "tr" ? tr || en : en || tr).trim() };
  }
  if (s?.newer_data) return { kind: "newerData", version: s.newer_data.app_version };
  return null;
}
