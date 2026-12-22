import "@astryxdesign/core/reset.css";
import "@astryxdesign/core/astryx.css";
import "./app.css";
import "./i18n";

import { StrictMode, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { Theme } from "@astryxdesign/core/theme";
import { InternationalizationProvider } from "@astryxdesign/core/i18n";
import trTR from "@astryxdesign/core/locales/tr-TR.generated.js";

import { themes, defaultThemeSlug } from "./astryx-themes";
import { PrefsProvider, usePrefs } from "./prefs";
import App from "./App";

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

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <PrefsProvider>
      <Themed>
        <App />
      </Themed>
    </PrefsProvider>
  </StrictMode>,
);
