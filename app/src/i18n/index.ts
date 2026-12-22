// App strings live in locales/en.json and locales/tr.json (react-i18next). Astryx's own
// component strings come from its tr-TR catalog through InternationalizationProvider.

import i18n from "i18next";
import { initReactI18next } from "react-i18next";

import en from "./locales/en.json";
import tr from "./locales/tr.json";
import { loadCachedPrefs, resolveLang, type Lang } from "../theme";

export const resources = { en: { translation: en }, tr: { translation: tr } } as const;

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
