// Right-click behaviour of the webviews, made to feel like a native Mac app: text fields and
// selected text get a native Cut / Copy / Paste / Select All menu (labels follow the app
// language); everywhere else there is no browser menu (Reload, Inspect Element...) in release
// builds. Development builds keep WebKit's menu outside text so Inspect Element stays
// reachable. A component that handles right-click itself (preventDefault in its own
// onContextMenu) is left alone.

import { Menu, PredefinedMenuItem } from "@tauri-apps/api/menu";

import i18n from "./i18n";

export type MenuItemKey = "cut" | "copy" | "paste" | "selectAll";

/** What to do with one contextmenu event. */
export type MenuPlan = "skip" | "default" | "none" | { items: MenuItemKey[] };

export interface TargetInfo {
  editable: boolean;
  readOnly: boolean;
  /** A password field: its text can never be cut or copied. */
  password: boolean;
  hasSelection: boolean;
}

export interface PlanOptions {
  /** A component already called preventDefault. */
  handled: boolean;
  /** Development build: keep WebKit's own menu where we show none. */
  debug: boolean;
  /** Native menus may be shown (needs the menu permission; the popover has none). */
  native: boolean;
}

const TEXT_INPUTS = new Set(["", "text", "search", "email", "url", "tel", "password", "number"]);

/** Describes the right-clicked element and the current selection. */
export function describeTarget(target: Element | null, selection: string): TargetInfo {
  const t = target as (Element & { type?: string; readOnly?: boolean; disabled?: boolean; isContentEditable?: boolean }) | null;
  const tag = t?.tagName ?? "";
  const type = (t?.type ?? "").toLowerCase();
  const editable = (tag === "INPUT" && TEXT_INPUTS.has(type)) || tag === "TEXTAREA" || t?.isContentEditable === true;
  return {
    editable,
    readOnly: editable && (t?.readOnly === true || t?.disabled === true),
    password: tag === "INPUT" && type === "password",
    hasSelection: selection.trim() !== "",
  };
}

export function planContextMenu(t: TargetInfo, o: PlanOptions): MenuPlan {
  if (o.handled) return "skip";
  const fallback = o.debug ? "default" : "none";
  if (!o.native) return fallback;
  if (t.password) return t.readOnly ? "none" : { items: ["paste", "selectAll"] };
  if (t.editable && !t.readOnly) return { items: ["cut", "copy", "paste", "selectAll"] };
  if (t.editable || t.hasSelection) return { items: ["copy", "selectAll"] };
  return fallback;
}

const PREDEFINED = { cut: "Cut", copy: "Copy", paste: "Paste", selectAll: "SelectAll" } as const;

async function popup(items: MenuItemKey[]): Promise<void> {
  const built = await Promise.all(
    items.map((k) => PredefinedMenuItem.new({ item: PREDEFINED[k], text: i18n.t(`contextMenu.${k}`) })),
  );
  const menu = await Menu.new({ items: built });
  try {
    await menu.popup(); // resolves once the menu is dismissed
  } finally {
    // Free the native menu and its items (they are resources held by the Rust side).
    await menu.close();
    await Promise.all(built.map((i) => i.close()));
  }
}

/** Installs the right-click handler on this window (bubble phase, after React's handlers). */
export function installContextMenu(opts: { native: boolean }): void {
  const debug = import.meta.env.DEV;
  window.addEventListener("contextmenu", (e) => {
    const target = e.target instanceof Element ? e.target : null;
    const info = describeTarget(target, window.getSelection()?.toString() ?? "");
    const plan = planContextMenu(info, { handled: e.defaultPrevented, debug, native: opts.native });
    if (plan === "skip" || plan === "default") return;
    e.preventDefault();
    if (plan === "none") return;
    // The native items act on the focused element: make it the right-clicked field.
    if (info.editable && target instanceof HTMLElement && document.activeElement !== target) target.focus();
    void popup(plan.items).catch(() => {});
  });
}
