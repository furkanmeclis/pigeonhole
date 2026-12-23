// Checks the built site: node scripts/check.mjs (after `pnpm build`).
// Both languages must be complete, every link and file must exist, every video must have its posters.
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { released } from "../src/data/changelog.mjs";
import { AUDIENCES, LANGS, PAGES, T } from "../src/i18n/index.mjs";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.join(root, "dist");
const problems = [];
const expect = (ok, message) => ok || problems.push(message);

// ---------------------------------------------------------------- the copy
const leaves = (value, at = "") =>
  value !== null && typeof value === "object" ? Object.entries(value).flatMap(([k, v]) => leaves(v, `${at}.${k}`)) : [[at, value]];
const copy = Object.fromEntries(LANGS.map((l) => [l, new Map(leaves(T[l]))]));
for (const a of LANGS)
  for (const b of LANGS) for (const key of copy[a].keys()) expect(copy[b].has(key), `copy: ${key} is in ${a} but not in ${b}`);
for (const l of LANGS) for (const [key, value] of copy[l]) expect(value !== "" || key.endsWith(".code"), `copy: ${l}${key} is empty`);

// ---------------------------------------------------------------- the changelog
const notes = (file) =>
  released(readFileSync(path.join(root, file), "utf8"))
    .map((v) => `${v.version} of ${v.date} with ${v.sections.map((s) => s.entries.length).join(" + ")} entries`)
    .join(", ");
const [english, turkish] = [notes("../CHANGELOG.md"), notes("src/data/changelog.tr.md")];
expect(english === turkish, `changelog: CHANGELOG.md has ${english}, changelog.tr.md has ${turkish}`);

// ---------------------------------------------------------------- the pages
const file = (url) => path.join(dist, decodeURIComponent(url), url.endsWith("/") ? "index.html" : "");
const attrs = (html, name) => [...html.matchAll(new RegExp(`\\s${name}="([^"]*)"`, "g"))].map((m) => m[1].replaceAll("&amp;", "&"));
const alternates = (html) =>
  Object.fromEntries([...html.matchAll(/<link rel="alternate" hreflang="([^"]+)" href="([^"]+)"/g)].map((m) => [m[1], new URL(m[2]).pathname]));
const pages = [];
for (const page of PAGES)
  for (const lang of LANGS) {
    const url = page.path(lang);
    if (!existsSync(file(url))) {
      problems.push(`${url}: not built`);
      continue;
    }
    const html = readFileSync(file(url), "utf8");
    pages.push([url, html]);
    expect(html.includes(`<html lang="${lang}"`), `${url}: wrong lang attribute`);
    expect((html.match(/<h1[\s>]/g) ?? []).length === 1, `${url}: needs exactly one h1`);
    const links = alternates(html);
    for (const other of LANGS) expect(links[other] === page.path(other), `${url}: hreflang ${other} points to ${links[other]}`);
    expect(links["x-default"], `${url}: no x-default`);
    const canonical = /<link rel="canonical" href="([^"]+)"/.exec(html)?.[1];
    expect(canonical && new URL(canonical).pathname === url, `${url}: canonical is ${canonical}`);
    for (const other of LANGS.filter((l) => l !== lang)) {
      const label = T[other].self;
      expect(html.includes(`hreflang="${other}" lang="${other}">${label}</a>`), `${url}: no link to ${label}`);
    }
  }
for (const extra of ["/", "/404.html"]) {
  expect(existsSync(file(extra)), `${extra}: not built`);
  if (existsSync(file(extra))) pages.push([extra, readFileSync(file(extra), "utf8")]);
}

for (const [url, html] of pages) {
  const refs = ["href", "src", "poster"].flatMap((name) => attrs(html, name)).filter((r) => /^[/#]/.test(r));
  for (const ref of new Set(refs)) {
    const [target, hash] = ref.split("#");
    const at = target || url;
    if (!existsSync(file(at))) problems.push(`${url}: ${ref} does not exist`);
    else if (hash && !hash.startsWith("t=")) {
      const ids = attrs(readFileSync(file(at), "utf8"), "id");
      expect(ids.includes(hash), `${url}: ${ref} has no such section`);
    }
  }
}

// ---------------------------------------------------------------- the videos
for (const id of AUDIENCES)
  for (const lang of LANGS) {
    const name = `${id}-${lang}`;
    for (const ext of ["mp4", "jpg", "webp"]) {
      const at = path.join(dist, "videos", `${name}.${ext}`);
      expect(existsSync(at) && statSync(at).size > 0, `videos/${name}.${ext}: missing`);
    }
    const { duration, steps } = JSON.parse(readFileSync(path.join(root, "src/data/videos", `${name}.json`), "utf8"));
    expect(duration >= 30 && duration <= 45, `${name}: ${duration} s is outside 30 to 45 s`);
    expect(steps.length === T[lang].steps.length, `${name}: ${steps.length} steps`);
    expect(steps.every((s, i) => s < duration && (i === 0 || s > steps[i - 1])), `${name}: steps out of order`);
  }

// ---------------------------------------------------------------- the styles
for (const name of readdirSync(path.join(root, "src/styles")))
  expect(!readFileSync(path.join(root, "src/styles", name), "utf8").includes("FILL ME"), `src/styles/${name}: unfinished value`);

if (problems.length) {
  console.error(problems.map((p) => `✗ ${p}`).join("\n"));
  process.exit(1);
}
console.log(`ok: ${pages.length} pages, ${copy.en.size} texts in ${LANGS.length} languages, ${AUDIENCES.length * LANGS.length} videos`);
