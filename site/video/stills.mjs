// Draws single frames, for checking: node stills.mjs <scenario> <lang> <out.jpg> 0 1.5 3 ...
// Times may be seconds or a fraction with a percent sign. The frames are laid out on one sheet.

import { execFileSync } from "node:child_process";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { chrome } from "./lib/chrome.mjs";
import { serve } from "./lib/serve.mjs";

const [id, lang, out, ...times] = process.argv.slice(2);
const cols = Number(process.env.COLS ?? 3);
const w = Number(process.env.W ?? 800);
const srv = await serve();
const browser = await chrome();
const page = await browser.newPage({ viewport: { width: 1920, height: 1080 } });
page.on("pageerror", (e) => console.error("page:", e.message));
page.on("console", (m) => m.type() === "error" && console.error("console:", m.text()));
await page.goto(`${srv.url}/video/scene/index.html?id=${id}&lang=${lang}`);
await page.waitForFunction(() => window.READY, null, { timeout: 15000 });
const meta = await page.evaluate(() => window.META);
console.log(JSON.stringify({ ...meta, events: meta.events.length }));
const dir = await mkdtemp(path.join(os.tmpdir(), "stills-"));
const files = [];
for (const [i, s] of times.entries()) {
  const t = s.endsWith("%") ? (parseFloat(s) / 100) * meta.duration : Number(s);
  await page.evaluate((x) => window.setTime(x), t);
  files.push(path.join(dir, `${i}.jpg`));
  await writeFile(files.at(-1), await page.screenshot({ type: "jpeg", quality: 92 }));
}
await browser.close();
srv.close();
const h = Math.round((w * 9) / 16);
const f = files.map((_, i) => `[${i}]scale=${w}:${h}[s${i}]`).join(";") + (files.length > 1 ? ";" + files.map((_, i) => `[s${i}]`).join("") + `xstack=inputs=${files.length}:fill=white:layout=` + files.map((_, i) => `${(i % cols) * (w + 6)}_${Math.floor(i / cols) * (h + 6)}`).join("|") : ";[s0]null");
execFileSync(process.env.FFMPEG ?? "/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg", ["-hide_banner", "-loglevel", "error", "-y", ...files.flatMap((x) => ["-i", x]), "-filter_complex", f, "-frames:v", "1", "-q:v", "2", out]);
await rm(dir, { recursive: true });
