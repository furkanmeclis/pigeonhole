// Pigeonhole's Astryx theme: Neutral's type, spacing and component rules with the logo's
// colors (colors.ts). Rebuild after every edit: pnpm exec astryx theme build src/themes/pigeonhole/pigeonholeTheme.ts

import { defineTheme, type TokenValue } from "@astryxdesign/core/theme";
import { neutralTheme } from "@astryxdesign/theme-neutral/built";

import { colors } from "./colors";

const tokens: Record<string, TokenValue> = Object.fromEntries(Object.entries(colors).map(([k, [light, dark]]) => [k, [light, dark]]));

export const pigeonholeTheme = defineTheme({
  name: "pigeonhole",
  extends: neutralTheme,
  tokens,
  components: {
    // The selected navigation row takes a sky tint and an accent bar, so the current page reads
    // at a glance in both modes.
    item: {
      selected: {
        backgroundColor: "var(--color-accent-muted)",
        boxShadow: "inset 3px 0 0 var(--color-accent)",
      },
    },
    // Status badges sit on soft tints, so a long list of "OK" rows stays calm; the solid
    // brand fills are kept for buttons and bars.
    badge: {
      "variant:success": { backgroundColor: "var(--color-success-muted)", color: "var(--color-on-success-muted)" },
      "variant:info": { backgroundColor: "var(--color-info-muted)", color: "var(--color-on-info-muted)" },
      "variant:warning": { backgroundColor: "var(--color-warning-muted)", color: "var(--color-on-warning-muted)" },
      "variant:error": { backgroundColor: "var(--color-error-muted)", color: "var(--color-on-error-muted)" },
    },
    // Danger buttons (kill switch, remove, revoke) read as coral, not gray.
    button: {
      "variant:destructive": {
        backgroundColor: "var(--color-error-muted)",
        color: "var(--color-on-error-muted)",
      },
    },
  },
});
