// In-app updates (Rust: updater.rs). The shell checks the release feed at start and every
// 6 hours; this hook mirrors its state in the main window and the menu-bar popover.

import { useEffect, useState } from "react";
import { invoke } from "@tauri-apps/api/core";
import { listen } from "@tauri-apps/api/event";

export interface AvailableUpdate {
  version: string;
  /** Release highlights, Markdown bullets. */
  notes: string;
  /** Unix seconds. */
  date: number | null;
}

export interface UpdateState {
  current: string;
  available: AvailableUpdate | null;
  checking: boolean;
  /** Unix seconds. */
  last_checked: number | null;
  phase: "idle" | "downloading" | "installing";
  downloaded: number;
  total: number | null;
  error: string | null;
}

export const updates = {
  state: () => invoke<UpdateState>("update_state"),
  check: () => invoke<UpdateState>("update_check"),
  /** Downloads, installs and restarts; resolves only if it failed before the restart. */
  install: () => invoke<void>("update_install"),
};

/** The release notes as plain lines: "- **Bold** text" becomes "Bold text". */
export function noteLines(notes: string): string[] {
  return notes
    .split("\n")
    .map((l) => l.trim())
    .filter((l) => l.startsWith("- ") || l.startsWith("* "))
    .map((l) =>
      l
        .slice(2)
        .replace(/\[([^\]]+)\]\([^)]*\)/g, "$1")
        .replace(/[*_`]/g, "")
        .trim(),
    )
    .filter(Boolean);
}

/**
 * Current update state; follows the shell's "update-state" event. `listenEvents` is false in
 * the popover, which has no event permission and reads the state each time it opens.
 */
export function useUpdateState(listenEvents = true): UpdateState | null {
  const [s, setS] = useState<UpdateState | null>(null);
  useEffect(() => {
    let alive = true;
    void updates
      .state()
      .then((v) => alive && setS(v))
      .catch(() => {});
    if (!listenEvents) {
      const onFocus = () => void updates.state().then((v) => alive && setS(v)).catch(() => {});
      window.addEventListener("focus", onFocus);
      return () => {
        alive = false;
        window.removeEventListener("focus", onFocus);
      };
    }
    const un = listen<UpdateState>("update-state", (e) => alive && setS(e.payload));
    return () => {
      alive = false;
      void un.then((f) => f());
    };
  }, [listenEvents]);
  return s;
}
