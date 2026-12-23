// Commands the Rust shell offers the menu-bar popover (capabilities/tray.json) and, for
// notification_permission, autostart_* and quit_app, the main window (capabilities/default.json).

import { invoke } from "@tauri-apps/api/core";

import type { Page } from "./App";

export interface ShellState {
  /** The sidecar is up; control API calls will work. */
  ready: boolean;
  /** Another Pigeonhole instance holds the data directory. */
  already_running: boolean;
  /** The app is locked until it is updated; the main window says why. */
  locked: "update_required" | "newer_data" | null;
}

/** System notification permission, as the Rust shell reports it (notify.rs). */
/** "unavailable": this process cannot post notifications at all (macOS build without a bundle identifier). */
export type NotificationPermission = "granted" | "denied" | "unknown" | "unavailable";

/** Open at login (autostart.rs). "blocked": turned off in macOS System Settings, where only the owner can allow it. */
export type Autostart = "on" | "off" | "blocked";

export const shell = {
  state: () => invoke<ShellState>("shell_state"),
  retry: () => invoke<void>("retry_sidecar"),
  /** Closes the popover and shows the main window, on `page` if given. */
  openMain: (page?: Page) => invoke<void>("open_main", { page: page ?? null }),
  hidePopover: () => invoke<void>("hide_tray"),
  quit: () => invoke<void>("quit_app"),
  /** Main window only: whether notifications are allowed; `request` asks the system (macOS). */
  notificationPermission: (request: boolean) => invoke<NotificationPermission>("notification_permission", { request }),
  /** Main window only: whether the app opens at login. */
  autostart: () => invoke<Autostart>("autostart_state"),
  /** Main window only: turns open at login on or off; the answer is the state afterwards. */
  setAutostart: (on: boolean) => invoke<Autostart>("autostart_set", { on }),
};
