// Theme and language preference resolution. Preferences are stored by the sidecar
// (ui_theme / ui_locale settings) and cached in localStorage for the first paint.

import type { UiLocale, UiTheme } from "./api";

export type ResolvedTheme = "light" | "dark";
export type Lang = "en" | "tr";

export const LANGS: Lang[] = ["en", "tr"];

/** The theme to show: an explicit choice wins, "system" follows the OS. */
export function resolveTheme(pref: UiTheme, systemDark: boolean): ResolvedTheme {
  if (pref === "light" || pref === "dark") return pref;
  return systemDark ? "dark" : "light";
}

/** The UI language: an explicit choice wins, "system" uses the OS language (Turkish or English). */
export function resolveLang(pref: UiLocale, systemLanguages: readonly string[]): Lang {
  if (pref === "en" || pref === "tr") return pref;
  for (const l of systemLanguages) {
    const base = l.toLowerCase().split(/[-_]/)[0];
    if (base === "tr") return "tr";
    if (base === "en") return "en";
  }
  return "en";
}

export function isUiTheme(v: unknown): v is UiTheme {
  return v === "system" || v === "light" || v === "dark";
}

export function isUiLocale(v: unknown): v is UiLocale {
  return v === "system" || v === "en" || v === "tr";
}

const CACHE_KEY = "pigeonhole.prefs";

export interface Prefs {
  locale: UiLocale;
  theme: UiTheme;
}

export function loadCachedPrefs(): Prefs {
  try {
    const raw = JSON.parse(localStorage.getItem(CACHE_KEY) ?? "{}");
    return {
      locale: isUiLocale(raw.locale) ? raw.locale : "system",
      theme: isUiTheme(raw.theme) ? raw.theme : "system",
    };
  } catch {
    return { locale: "system", theme: "system" };
  }
}

export function saveCachedPrefs(p: Prefs): void {
  try {
    localStorage.setItem(CACHE_KEY, JSON.stringify(p));
  } catch {
    // storage unavailable: the sidecar copy is the source of truth anyway
  }
}
