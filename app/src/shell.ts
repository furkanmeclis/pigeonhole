// Commands the Rust shell offers the menu-bar popover (capabilities/tray.json).

import { invoke } from "@tauri-apps/api/core";

import type { Page } from "./App";

export interface ShellState {
  /** The sidecar is up; control API calls will work. */
  ready: boolean;
  /** Another Pigeonhole instance holds the data directory. */
  already_running: boolean;
}

export const shell = {
  state: () => invoke<ShellState>("shell_state"),
  retry: () => invoke<void>("retry_sidecar"),
  /** Closes the popover and shows the main window, on `page` if given. */
  openMain: (page?: Page) => invoke<void>("open_main", { page: page ?? null }),
  hidePopover: () => invoke<void>("hide_tray"),
  quit: () => invoke<void>("quit_app"),
};
