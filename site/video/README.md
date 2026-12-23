# Walkthrough videos

Five walkthroughs of 44 seconds in Turkish and English. Each one follows the real order of use:
create a project, choose the chats, connect the agent, approve it, watch it work.

The app in the videos is the real frontend. `mock/server.mjs` stands in for the sidecar's control
API with invented data, so no WhatsApp account, phone or running sidecar is involved.

## Making them again

You need macOS, Google Chrome, Node.js 22, `playwright-core`, `cwebp` and an `ffmpeg` with x264 and
AAC. `lib/chrome.mjs` finds `playwright-core`; set `PLAYWRIGHT_CORE` to point at another copy.

```bash
(cd ../../app && pnpm install && pnpm build)   # the frontend to photograph, in app/dist
node capture.mjs                               # clicks through the app, writes .cache/shots
node stills.mjs developers tr out.jpg 0 10 20  # a few frames on one sheet, to check a change
bash render-all.sh                             # all ten videos with sound and posters
node screens.mjs                               # the screenshots used on the pages
```

`ONLY="sales"` limits `render-all.sh` to one scenario. `capture.mjs` and `screens.mjs` take
`--only`, `--lang` and `--dist`.

## How it works

- `scenarios.mjs` holds the story of each video: names, messages, what the agent does. The site
  reads the same file for the conversations on the audience pages.
- `scene/` draws the video. The page has one function, `window.setTime(t)`, that draws the frame for
  second `t` and depends on nothing else, so a frame always looks the same.
- `render.mjs` asks for the frames one by one, pipes them into `ffmpeg` and saves frame 0 as the
  poster. The start of each step goes to `../src/data/videos/`, where the site gets its chapter links.
- `audio.mjs` synthesizes the music and the sounds. There are no samples.

The social preview images `../public/og-*.jpg` are a frame near the end of the developers video:

```bash
ffmpeg -ss 43 -i ../public/videos/developers-en.mp4 -frames:v 1 -vf "scale=1200:-2,crop=1200:630" -q:v 3 ../public/og-en.jpg
```
