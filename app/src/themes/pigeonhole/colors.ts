// Pigeonhole's color roles, from the logo (assets/brand/icon.svg) and its generated palette
// (pigeonhole.palette.ts). Every value is a solid color, [light, dark], so the contrast test
// (colors.test.ts) can check each text/fill pair without guessing what lies underneath.

import { palette } from "./pigeonhole.palette";

/** The logo's colors. */
export const BRAND = {
  navy: "#151C38",
  sky: "#5AB8FF",
  amber: "#FFC94A",
  coral: "#FF7A59",
  mint: "#3DD6A3",
  white: "#FFFFFF",
} as const;

const { navy, sky, amber, coral, mint } = palette;

/** `a` mixed into `b` by `t` (0..1), as #rrggbb: tints of the brand colors on a surface. */
export function mix(a: string, b: string, t: number): string {
  const n = (h: string) => parseInt(h.slice(1), 16);
  const [x, y] = [n(a), n(b)];
  const c = (sh: number) => Math.round(((x >> sh) & 255) * t + ((y >> sh) & 255) * (1 - t));
  return `#${((c(16) << 16) | (c(8) << 8) | c(0)).toString(16).padStart(6, "0")}`;
}

/** Dark-mode tints: each status hue laid over the navy card, so they sit in the same family. */
const DARK_CARD = palette.navy.dark[15];
const darkTint = (hex: string, t = 0.22) => mix(hex, DARK_CARD, t);

/** Sky mixed into the surface: the selected row and other accent tints. */
const SKY_TINT = { light: "#DDF0FF", dark: "#203A5E" } as const;

export type Pair = readonly [light: string, dark: string];

/**
 * Semantic roles. Sky is the accent, mint success / connected, amber warning / pending / quiet
 * hours, coral danger / denied / kill switch; navy is the dark-mode surface and the light-mode
 * strong text.
 */
export const colors = {
  // Surfaces: a cool navy-tinted gray in light, the logo's navy in dark.
  "--color-background-body": [navy.light[95], BRAND.navy],
  "--color-background-surface": [BRAND.white, navy.dark[15]],
  "--color-background-card": [BRAND.white, navy.dark[15]],
  "--color-background-popover": [BRAND.white, navy.dark[15]],
  "--color-background-muted": [navy.light[95], navy.dark[20]],
  "--color-background-inverted": [BRAND.navy, navy.dark[95]],

  // Text
  "--color-text-primary": [BRAND.navy, navy.dark[95]],
  "--color-text-secondary": [navy.light[35], navy.dark[75]],
  "--color-text-disabled": [navy.light[65], navy.dark[45]],
  "--color-text-accent": [sky.light[40], sky.dark[75]],
  "--color-text-info": [sky.light[40], sky.dark[75]],
  "--color-text-success": [mint.light[40], mint.dark[75]],
  "--color-text-warning": [amber.light[35], amber.dark[80]],
  "--color-text-error": [coral.light[40], coral.dark[75]],

  // Icons
  "--color-icon-primary": [BRAND.navy, navy.dark[95]],
  "--color-icon-secondary": [navy.light[45], navy.dark[70]],
  "--color-icon-disabled": [navy.light[65], navy.dark[45]],
  "--color-icon-accent": [sky.light[45], sky.dark[70]],

  // Accent: the logo's sky blue in both modes, with navy on it.
  "--color-accent": [BRAND.sky, BRAND.sky],
  "--color-on-accent": [BRAND.navy, BRAND.navy],
  "--color-accent-muted": [SKY_TINT.light, SKY_TINT.dark],
  "--focus-outline-color": [sky.light[45], BRAND.sky],

  // Status fills, each with its text color.
  "--color-info": [BRAND.sky, BRAND.sky],
  "--color-on-info": [BRAND.navy, BRAND.navy],
  "--color-success": [BRAND.mint, BRAND.mint],
  "--color-on-success": [BRAND.navy, BRAND.navy],
  "--color-warning": [BRAND.amber, BRAND.amber],
  "--color-on-warning": [BRAND.navy, BRAND.navy],
  "--color-error": [coral.light[45], BRAND.coral],
  "--color-on-error": [BRAND.white, BRAND.navy],

  // Muted status backgrounds (banners, badges) and the text on them.
  "--color-info-muted": [sky.light[95], darkTint(BRAND.sky)],
  "--color-on-info-muted": [sky.light[25], sky.dark[85]],
  "--color-success-muted": [mint.light[95], darkTint(BRAND.mint)],
  "--color-on-success-muted": [mint.light[25], mint.dark[85]],
  "--color-warning-muted": [amber.light[95], darkTint(BRAND.amber)],
  "--color-on-warning-muted": [amber.light[25], amber.dark[85]],
  "--color-error-muted": [coral.light[95], darkTint(BRAND.coral)],
  "--color-on-error-muted": [coral.light[30], coral.dark[85]],

  // Borders and effects
  "--color-border-emphasized": [navy.light[85], navy.dark[35]],
  "--color-border-control": [navy.light[55], navy.dark[55]],
  "--color-skeleton": [navy.light[90], navy.dark[25]],
  "--color-track": [navy.light[90], navy.dark[25]],

  // Named badge colors map onto the brand families.
  "--color-background-blue": [sky.light[95], darkTint(BRAND.sky)],
  "--color-text-blue": [sky.light[30], sky.dark[85]],
  "--color-icon-blue": [sky.light[40], sky.dark[75]],
  "--color-border-blue": [sky.light[80], sky.dark[40]],
  "--color-background-green": [mint.light[95], darkTint(BRAND.mint)],
  "--color-text-green": [mint.light[30], mint.dark[85]],
  "--color-icon-green": [mint.light[40], mint.dark[75]],
  "--color-border-green": [mint.light[80], mint.dark[40]],
  "--color-background-yellow": [amber.light[95], darkTint(BRAND.amber)],
  "--color-text-yellow": [amber.light[30], amber.dark[85]],
  "--color-icon-yellow": [amber.light[40], amber.dark[80]],
  "--color-border-yellow": [amber.light[80], amber.dark[40]],
  "--color-background-orange": [amber.light[90], darkTint(BRAND.amber, 0.3)],
  "--color-text-orange": [amber.light[25], amber.dark[90]],
  "--color-icon-orange": [amber.light[35], amber.dark[80]],
  "--color-border-orange": [amber.light[75], amber.dark[45]],
  "--color-background-red": [coral.light[95], darkTint(BRAND.coral)],
  "--color-text-red": [coral.light[30], coral.dark[85]],
  "--color-icon-red": [coral.light[40], coral.dark[75]],
  "--color-border-red": [coral.light[80], coral.dark[40]],
  "--color-background-gray": [navy.light[90], navy.dark[25]],
  "--color-text-gray": [navy.light[20], navy.dark[90]],
  "--color-icon-gray": [navy.light[40], navy.dark[70]],
  "--color-border-gray": [navy.light[85], navy.dark[30]],

  // Chart colors: the brand hues, deep enough to read on the card in light mode.
  "--color-data-categorical-blue": [sky.light[55], BRAND.sky],
  "--color-data-categorical-teal": [mint.light[50], BRAND.mint],
  "--color-data-categorical-green": [mint.light[50], BRAND.mint],
  "--color-data-categorical-orange": [amber.light[55], BRAND.amber],
  "--color-data-categorical-red": [coral.light[55], BRAND.coral],
  "--color-data-neutral": [navy.light[60], navy.dark[55]],
} as const satisfies Record<string, Pair>;

export type ColorToken = keyof typeof colors;

/** The text/fill pairs the UI draws, with the WCAG minimum each must meet. */
export const CONTRAST_PAIRS: { fg: ColorToken; bg: ColorToken; min: number }[] = [
  ...(["--color-background-body", "--color-background-surface", "--color-background-card", "--color-background-muted"] as const).flatMap((bg) => [
    { fg: "--color-text-primary" as const, bg, min: 4.5 },
    { fg: "--color-text-secondary" as const, bg, min: 4.5 },
    { fg: "--color-text-accent" as const, bg, min: 4.5 },
    { fg: "--color-text-info" as const, bg, min: 4.5 },
    { fg: "--color-text-success" as const, bg, min: 4.5 },
    { fg: "--color-text-warning" as const, bg, min: 4.5 },
    { fg: "--color-text-error" as const, bg, min: 4.5 },
    { fg: "--color-icon-primary" as const, bg, min: 3 },
    { fg: "--color-icon-secondary" as const, bg, min: 3 },
    { fg: "--color-icon-accent" as const, bg, min: 3 },
    { fg: "--color-border-control" as const, bg, min: 3 },
    { fg: "--focus-outline-color" as const, bg, min: 3 },
  ]),
  { fg: "--color-on-accent", bg: "--color-accent", min: 4.5 },
  { fg: "--color-on-info", bg: "--color-info", min: 4.5 },
  { fg: "--color-on-success", bg: "--color-success", min: 4.5 },
  { fg: "--color-on-warning", bg: "--color-warning", min: 4.5 },
  { fg: "--color-on-error", bg: "--color-error", min: 4.5 },
  { fg: "--color-on-info-muted", bg: "--color-info-muted", min: 4.5 },
  { fg: "--color-on-success-muted", bg: "--color-success-muted", min: 4.5 },
  { fg: "--color-on-warning-muted", bg: "--color-warning-muted", min: 4.5 },
  { fg: "--color-on-error-muted", bg: "--color-error-muted", min: 4.5 },
  // Tone chips (src/ui/ToneIcon): status icons on their own tint.
  { fg: "--color-icon-accent", bg: "--color-accent-muted", min: 3 },
  { fg: "--color-text-success", bg: "--color-success-muted", min: 3 },
  { fg: "--color-text-warning", bg: "--color-warning-muted", min: 3 },
  { fg: "--color-text-error", bg: "--color-error-muted", min: 3 },
  { fg: "--color-icon-secondary", bg: "--color-background-muted", min: 3 },
  { fg: "--color-text-primary", bg: "--color-accent-muted", min: 4.5 },
  { fg: "--color-text-secondary", bg: "--color-accent-muted", min: 4.5 },
  ...(["blue", "green", "yellow", "orange", "red", "gray"] as const).map((c) => ({
    fg: `--color-text-${c}` as ColorToken,
    bg: `--color-background-${c}` as ColorToken,
    min: 4.5,
  })),
  ...(["blue", "teal", "orange", "red"] as const).map((c) => ({
    fg: `--color-data-categorical-${c}` as ColorToken,
    bg: "--color-background-card" as ColorToken,
    min: 3,
  })),
];
