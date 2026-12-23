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
  /** It upgrades the database: the installed version cannot open the data afterwards. */
  one_way: boolean;
}

/** The installed version is below the oldest one that may still run. */
export interface RequiredUpdate {
  minimum_version: string;
  reason: { en: string; tr: string };
}

export interface UpdateState {
  current: string;
  available: AvailableUpdate | null;
  required: RequiredUpdate | null;
  /** A newer version upgraded the data; `app_version` is the one that last used it. */
  newer_data: { app_version: string | null } | null;
  checking: boolean;
  /** Unix seconds. */
  last_checked: number | null;
  phase: "idle" | "downloading" | "installing";
  downloaded: number;
  total: number | null;
  error: string | null;
}

export const RELEASES_URL = "https://github.com/furkanmeclis/pigeonhole/releases";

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
