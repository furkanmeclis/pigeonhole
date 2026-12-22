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
    // Danger buttons (kill switch, remove, revoke) read as coral, not gray.
    button: {
      "variant:destructive": {
        backgroundColor: "var(--color-error-muted)",
        color: "var(--color-on-error-muted)",
      },
    },
  },
});
