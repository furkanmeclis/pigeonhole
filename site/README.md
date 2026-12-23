# Pigeonhole website

The Turkish and English site for Pigeonhole: static pages built with [Astro](https://astro.build),
no trackers, no cookies, no external requests.

```bash
pnpm install
pnpm dev                    # http://localhost:4321
pnpm build && pnpm check    # writes dist/ and checks it
```

`pnpm check` fails when a text exists in one language only, a page has no counterpart in the other
language, a link or file is missing, or a video is without its poster.

## Where things are

| Path | What it holds |
| --- | --- |
| `src/i18n/tr.mjs`, `src/i18n/en.mjs` | Every text on the site. Both files have the same shape. |
| `src/data/release.mjs` | Whether a version can be downloaded yet. |
| `src/pages/[lang]/index.astro` | The home page. |
| `src/pages/[lang]/[audience].astro` | One page per audience: developers, sales, support, small businesses, agencies. |
| `src/styles/` | `tokens.css` has the colours, type and spacing for both themes. |
| `src/assets/screens/` | Photographs of the app, made by `video/screens.mjs`. |
| `public/videos/` | The ten walkthroughs with their posters, made by [`video/`](video/README.md). |

All people, numbers, groups and messages on the site are invented.

## When a version is released

The site says that nothing is released yet. Once a release is on GitHub, set `RELEASE` in
`src/data/release.mjs` to its version, for example `"0.0.1"`. The install section and the download
button change with it.

## Vercel

Import the repository and set **Root Directory** to `site`. `vercel.json` has the rest: the build
command, the redirect from `/` to the visitor's language and the response headers. No environment
variable is needed. Canonical and hreflang addresses use the project's production domain; set
`SITE_URL` to override it.
