// Contact sheet of the captured states: node contact.mjs <scenario> <lang> <out.jpg>
import { readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
const [id, lang, out] = process.argv.slice(2);
const dir = `.cache/shots/${id}/${lang}`;
const m = JSON.parse(readFileSync(`${dir}/manifest.json`));
const list = Object.values(m.steps).flat().filter((s) => s.tag !== "type");
const args = list.flatMap((s) => ["-i", `${dir}/${s.file}`]);
const f = list.map((_, i) => `[${i}]scale=480:350[s${i}]`).join(";") + ";" + list.map((_, i) => `[s${i}]`).join("") + `xstack=inputs=${list.length}:fill=white:layout=` + list.map((_, i) => `${(i % 5) * 484}_${Math.floor(i / 5) * 354}`).join("|");
execFileSync("/opt/homebrew/opt/ffmpeg-full/bin/ffmpeg", ["-hide_banner", "-loglevel", "error", "-y", ...args, "-filter_complex", f, "-frames:v", "1", "-q:v", "3", out]);
