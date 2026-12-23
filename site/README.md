# Pigeonhole website

The Turkish and English site for Pigeonhole, at <https://furkanmeclis.github.io/pigeonhole/>: static
pages built with [Astro](https://astro.build), no trackers, no cookies, no external requests.

```bash
pnpm install
pnpm dev                    # http://localhost:4321
pnpm build && pnpm check    # writes dist/ and checks it
```

`pnpm check` fails when a text exists in one language only, a page has no counterpart in the other
language, a link leads nowhere or leaves out the path the site is served at, a page has no
title, text or picture for link previews, or a video is without its poster. It warns when a version has
no complete Turkish notes.

## Where things are

| Path | What it holds |
| --- | --- |
| `src/i18n/tr.mjs`, `src/i18n/en.mjs` | Every text on the site. Both files have the same shape. |
| `src/data/site.mjs` | The address the site is served at. Links to pages and to files in `public/` start from it. |
| `src/data/release.mjs` | The version the site offers, and the addresses of its installers. |
| `../CHANGELOG.md`, `src/data/changelog.tr.md` | The changelog page: the repository’s own file and its Turkish. |
| `src/pages/[lang]/index.astro` | The home page. |
| `src/pages/[lang]/[audience].astro` | One page per audience: developers, sales, support, small businesses, agencies. |
| `src/pages/[lang]/[changelog].astro` | The changelog page. |
| `src/styles/` | `tokens.css` has the colours, type and spacing for both themes. |
| `src/assets/screens/` | Photographs of the app, made by `video/screens.mjs`. |
| `public/videos/` | The ten walkthroughs with their posters, made by [`video/`](video/README.md). |

All people, numbers, groups and messages on the site are invented.

## Publishing

[`pages.yml`](../.github/workflows/pages.yml) builds the site and publishes it on GitHub Pages. It runs
when something in `site/` or `CHANGELOG.md` changes on `main`, when a release is published, and by hand
(*Actions → Pages → Run workflow*). The repository needs *Settings → Pages → Source: GitHub Actions*.

The workflow passes two values to the build:

| Variable | What it does | When it is not set |
| --- | --- | --- |
| `SITE_URL` | The address of the site, as the Pages settings have it. Its path comes before every link and file. | `http://localhost:4321` |
| `RELEASE_TAG` | The latest published release. The download buttons and the changelog page follow it. | The site says that nothing is released yet. |

To see the site as GitHub Pages serves it, run this and open <http://localhost:4321/pigeonhole/>:

```bash
SITE_URL=http://localhost:4321/pigeonhole RELEASE_TAG=v0.0.1 pnpm dev
```

After giving the site its own domain in the Pages settings, run the workflow once: every link is built
for the address.

## When a version is released

Nothing has to change here. Publishing the release on GitHub updates the download buttons, and the
changelog page shows the notes of that version from `CHANGELOG.md`. Notes for a version that is not
released yet stay hidden.

The Turkish notes are written by hand in `src/data/changelog.tr.md`, with the sections and entries in the
order of `CHANGELOG.md`; the best time is before the release. While a version has none, or entries are
missing, the Turkish page shows its English notes and says so.
