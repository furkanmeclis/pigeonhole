// Language and theme preferences. The sidecar stores them (ui_locale / ui_theme) so the tray
// follows the same language; localStorage keeps a copy for the first paint.

import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { getCurrentWindow } from "@tauri-apps/api/window";

import { api, type Settings, type UiLocale, type UiTheme } from "./api";
import { payload, subscribe } from "./events";
import { setLang, systemLanguages } from "./i18n";
import { isUiLocale, isUiTheme, loadCachedPrefs, resolveLang, resolveTheme, saveCachedPrefs, type Lang, type Prefs, type ResolvedTheme } from "./theme";

interface PrefsValue extends Prefs {
  lang: Lang;
  resolvedTheme: ResolvedTheme;
  setLocale: (l: UiLocale) => Promise<void>;
  setTheme: (t: UiTheme) => Promise<void>;
}

const Ctx = createContext<PrefsValue | null>(null);

function useSystemDark(): boolean {
  const q = "(prefers-color-scheme: dark)";
  const [dark, setDark] = useState(() => window.matchMedia?.(q).matches ?? false);
  useEffect(() => {
    const m = window.matchMedia?.(q);
    if (!m) return;
    const on = () => setDark(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return dark;
}

export function PrefsProvider({ children }: { children: ReactNode }) {
  const [prefs, setPrefs] = useState<Prefs>(loadCachedPrefs);
  const systemDark = useSystemDark();

  const apply = useCallback((s: Partial<Settings>) => {
    setPrefs((p) => {
      const next = {
        locale: isUiLocale(s.ui_locale) ? s.ui_locale : p.locale,
        theme: isUiTheme(s.ui_theme) ? s.ui_theme : p.theme,
      };
      saveCachedPrefs(next);
      return next;
    });
  }, []);

  useEffect(() => {
    let live = true;
    const load = () =>
      api
        .settings()
        .then((s) => live && apply(s))
        .catch(() => {});
    void load();
    const unsub = subscribe((ev) => {
      if (ev.event === "settings") {
        const s = payload<Settings>(ev);
        if (s) apply(s);
      } else if (ev.event === "open") void load();
    });
    return () => {
      live = false;
      unsub();
    };
  }, [apply]);

  const lang = resolveLang(prefs.locale, systemLanguages());
  const resolvedTheme = resolveTheme(prefs.theme, systemDark);

  useEffect(() => setLang(lang), [lang]);
  useEffect(() => {
    // Title bar follows the chosen theme; null = follow the system.
    getCurrentWindow()
      .setTheme(prefs.theme === "system" ? null : prefs.theme)
      .catch(() => {});
  }, [prefs.theme]);

  const setLocale = useCallback(
    async (l: UiLocale) => {
      apply({ ui_locale: l });
      apply(await api.putSettings({ ui_locale: l }));
    },
    [apply],
  );
  const setTheme = useCallback(
    async (t: UiTheme) => {
      apply({ ui_theme: t });
      apply(await api.putSettings({ ui_theme: t }));
    },
    [apply],
  );

  const value = useMemo(
    () => ({ ...prefs, lang, resolvedTheme, setLocale, setTheme }),
    [prefs, lang, resolvedTheme, setLocale, setTheme],
  );
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export function usePrefs(): PrefsValue {
  const v = useContext(Ctx);
  if (!v) throw new Error("usePrefs outside PrefsProvider");
  return v;
}
