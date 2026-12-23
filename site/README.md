# Pigeonhole website

The Turkish and English site for Pigeonhole: static pages built with [Astro](https://astro.build),
no trackers, no cookies, no external requests.

```bash
pnpm install
pnpm dev                    # http://localhost:4321
pnpm build && pnpm check    # writes dist/ and checks it
```

`pnpm check` fails when a text or a changelog entry exists in one language only, a page has no
counterpart in the other language, a link or file is missing, or a video is without its poster.

## Where things are

| Path | What it holds |
| --- | --- |
| `src/i18n/tr.mjs`, `src/i18n/en.mjs` | Every text on the site. Both files have the same shape. |
| `src/data/release.mjs` | The version the site offers, and the addresses of its installers. |
| `../CHANGELOG.md`, `src/data/changelog.tr.md` | The changelog page: the repository’s own file and its Turkish. |
| `src/pages/[lang]/index.astro` | The home page. |
| `src/pages/[lang]/[audience].astro` | One page per audience: developers, sales, support, small businesses, agencies. |
| `src/pages/[lang]/[changelog].astro` | The changelog page. |
| `src/styles/` | `tokens.css` has the colours, type and spacing for both themes. |
| `src/assets/screens/` | Photographs of the app, made by `video/screens.mjs`. |
| `public/videos/` | The ten walkthroughs with their posters, made by [`video/`](video/README.md). |

All people, numbers, groups and messages on the site are invented.

## When a version is released

Do this as soon as the release is public on GitHub. The download buttons use
`releases/latest/download/` with the version in the file name, so they stop working when a newer
release takes over.

1. Add the Turkish notes of the version to `src/data/changelog.tr.md`, in the order of
   `CHANGELOG.md`.
2. Set `RELEASE` in `src/data/release.mjs` to the version.

The changelog page starts at `RELEASE`: notes for a later version stay off the site until then.

## Vercel

Import the repository and set **Root Directory** to `site`. `vercel.json` has the rest: the build
command, the redirect from `/` to the visitor's language and the response headers. The build also
reads `../CHANGELOG.md`, so the project must keep Vercel's default of including files outside the
root directory. No environment variable is needed. Canonical and hreflang addresses use the
project's production domain; set `SITE_URL` to override it.
