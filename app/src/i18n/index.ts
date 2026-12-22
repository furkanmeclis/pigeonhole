// App strings live in locales/en.json and locales/tr.json (react-i18next). On Windows,
// locales/<lang>.windows.json replace the strings that name macOS things (this Mac, the menu
// bar, the Keychain, Homebrew). Astryx's own component strings come from its tr-TR catalog
// through InternationalizationProvider.

import i18n from "i18next";
import { initReactI18next } from "react-i18next";

import en from "./locales/en.json";
import tr from "./locales/tr.json";
import enWindows from "./locales/en.windows.json";
import trWindows from "./locales/tr.windows.json";
import { loadCachedPrefs, resolveLang, type Lang } from "../theme";
import { platform, type Platform } from "../platform";

type Tree = { [k: string]: string | Tree };

/** base with every string in overlay replacing the one at the same path. */
export function overlay<T extends Tree>(base: T, over: Tree): T {
  const out: Tree = { ...base };
  for (const [k, v] of Object.entries(over)) {
    const b = out[k];
    out[k] = typeof v === "object" && typeof b === "object" ? overlay(b, v) : v;
  }
  return out as T;
}

/** The app's strings for a platform. */
export function resourcesFor(p: Platform) {
  const win = p === "windows";
  return {
    en: { translation: (win ? overlay(en as Tree, enWindows) : en) as typeof en },
    tr: { translation: (win ? overlay(tr as Tree, trWindows) : tr) as typeof tr },
  } as const;
}

export const resources = resourcesFor(platform);

export function systemLanguages(): readonly string[] {
  return typeof navigator === "undefined" ? [] : navigator.languages?.length ? navigator.languages : [navigator.language];
}

const initialLang = resolveLang(loadCachedPrefs().locale, systemLanguages());
// Both pages (index.html, tray.html) ship lang="en"; set the real language before the first
// render. setLang keeps it in step when the locale changes.
if (typeof document !== "undefined") document.documentElement.lang = initialLang;

void i18n.use(initReactI18next).init({
  resources,
  lng: initialLang,
  fallbackLng: "en",
  interpolation: { escapeValue: false }, // React escapes
  returnNull: false,
});

export function setLang(l: Lang): void {
  if (i18n.language !== l) void i18n.changeLanguage(l);
  document.documentElement.lang = l;
}

export default i18n;
