// Renders one walkthrough: node render.mjs <scenario> <lang>
//
// Frames come from the scene page at 30 fps and go straight into ffmpeg together with the
// synthesized soundtrack. Frame 0 is the poster; it is saved next to the video as well.
// Output: ../public/videos/<scenario>-<lang>.{mp4,jpg} and ../src/data/videos/<scenario>-<lang>.json
//
//   WORKERS=3   pages that draw frames in parallel

import { execFileSync, spawn } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { once } from "node:events";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { soundtrack } from "./audio.mjs";
import { chrome } from "./lib/chrome.mjs";
import { serve } from "./lib/serve.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const [id, lang] = process.argv.slice(2);
const FPS = 30;
const WORKERS = Number(process.env.WORKERS ?? 2);
const ffmpeg = process.env.FFMPEG ?? "/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg";
const out = path.join(here, "../public/videos");
const data = path.join(here, "../src/data/videos");
const tmp = path.join(here, ".cache/render");
for (const d of [out, data, tmp]) mkdirSync(d, { recursive: true });

const srv = await serve();
const browser = await chrome({ args: ["--force-color-profile=srgb"] });
const pages = await Promise.all(
  Array.from({ length: WORKERS }, async () => {
    const ctx = await browser.newContext({ viewport: { width: 1920, height: 1080 } });
    const page = await ctx.newPage();
    page.on("pageerror", (e) => {
      console.error(`${id}-${lang}:`, e.message);
      process.exitCode = 1;
    });
    await page.goto(`${srv.url}/video/scene/index.html?id=${id}&lang=${lang}`);
    await page.waitForFunction(() => window.READY, null, { timeout: 30000 });
    const cdp = await ctx.newCDPSession(page);
    return {
      page,
      async frame(i, quality = 95) {
        await page.evaluate((t) => window.setTime(t), i / FPS);
        const { data: b } = await cdp.send("Page.captureScreenshot", { format: "jpeg", quality, optimizeForSpeed: true });
        return Buffer.from(b, "base64");
      },
    };
  }),
);

const meta = await pages[0].page.evaluate(() => window.META);
const total = Math.round(meta.duration * FPS);
const wav = path.join(tmp, `${id}-${lang}.wav`);
soundtrack(meta, wav);
writeFileSync(path.join(out, `${id}-${lang}.jpg`), await pages[0].frame(0, 88));

const enc = spawn(
  ffmpeg,
  ["-hide_banner", "-loglevel", "error", "-y", "-f", "image2pipe", "-c:v", "mjpeg", "-framerate", String(FPS), "-i", "-", "-i", wav,
    "-vf", "scale=in_range=full:out_range=tv:in_color_matrix=bt601:out_color_matrix=bt709,format=yuv420p",
    "-c:v", "libx264", "-preset", "slow", "-crf", "25", "-tune", "animation", "-g", "120", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709",
    "-c:a", "aac", "-b:a", "96k", "-movflags", "+faststart", path.join(out, `${id}-${lang}.mp4`)],
  { stdio: ["pipe", "inherit", "inherit"] },
);

// pages draw ahead of the encoder, which must receive frames in order
const ready = new Map();
let next = 0;
let written = 0;
let wake = () => {};
const draw = pages.map(async (p) => {
  while (next < total) {
    const i = next++;
    ready.set(i, await p.frame(i));
    wake();
    while (ready.size > 40) await new Promise((r) => setTimeout(r, 5));
  }
});
const t0 = Date.now();
while (written < total) {
  const b = ready.get(written);
  if (!b) {
    await Promise.race([new Promise((r) => (wake = r)), new Promise((r) => setTimeout(r, 50))]);
    continue;
  }
  ready.delete(written++);
  if (!enc.stdin.write(b)) await once(enc.stdin, "drain");
}
enc.stdin.end();
await Promise.all(draw);
const [code] = await once(enc, "close");
await browser.close();
srv.close();
if (code) throw new Error(`ffmpeg exited with ${code}`);

const { events, pace, ...keep } = meta;
writeFileSync(path.join(data, `${id}-${lang}.json`), `${JSON.stringify(keep)}\n`);
const mb = execFileSync("stat", ["-f", "%z", path.join(out, `${id}-${lang}.mp4`)], { encoding: "utf8" }) / 1e6;
console.log(`${id}-${lang}: ${meta.duration}s, ${total} frames in ${((Date.now() - t0) / 1000).toFixed(0)}s, ${mb.toFixed(1)} MB`);
