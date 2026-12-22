// Shared React root for both windows (main and the menu-bar popover): Astryx theme and
// language follow the sidecar's ui_theme / ui_locale settings live.

import "@astryxdesign/core/reset.css";
import "@astryxdesign/core/astryx.css";
// Figtree, the type the Pigeonhole theme inherits from Neutral, from font files in the package.
import "@astryxdesign/theme-neutral/fonts.css";
import "./app.css";
import "./i18n";

import { StrictMode, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { Theme } from "@astryxdesign/core/theme";
import { InternationalizationProvider } from "@astryxdesign/core/i18n";
import trTR from "@astryxdesign/core/locales/tr-TR.generated.js";

import { themes, defaultThemeSlug } from "./astryx-themes";
import { PrefsProvider, usePrefs } from "./prefs";

function Themed({ children }: { children: ReactNode }) {
  const { theme, lang } = usePrefs();
  return (
    <Theme theme={themes[defaultThemeSlug]} mode={theme}>
      <InternationalizationProvider locale={lang === "tr" ? "tr-TR" : "en"} messages={{ "tr-TR": trTR }}>
        {children}
      </InternationalizationProvider>
    </Theme>
  );
}

export function renderRoot(app: ReactNode): void {
  createRoot(document.getElementById("root")!).render(
    <StrictMode>
      <PrefsProvider>
        <Themed>{app}</Themed>
      </PrefsProvider>
    </StrictMode>,
  );
}
