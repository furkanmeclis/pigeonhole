// Checks the built site: node scripts/check.mjs (after `pnpm build`, with the same SITE_URL and
// RELEASE_TAG). Both languages must be complete, every link must lead to a file under the path the
// site is served at, every video must have its posters. Turkish notes that are missing from the
// changelog only give a warning, because the page then shows the English ones.
import { existsSync, readFileSync, readdirSync, statSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { shape, versions } from "../src/data/changelog.mjs";
import { DOWNLOADS, RELEASE } from "../src/data/release.mjs";
import { BASE, ORIGIN } from "../src/data/site.mjs";
import { AUDIENCES, LANGS, PAGES, T, homePath, rootPath } from "../src/i18n/index.mjs";

const root = path.join(path.dirname(fileURLToPath(import.meta.url)), "..");
const dist = path.join(root, "dist");
const problems = [];
const warnings = [];
const expect = (ok, message) => ok || problems.push(message);
const advise = (ok, file, message) => ok || warnings.push([file, message]);

// ---------------------------------------------------------------- the copy
const leaves = (value, at = "") =>
  value !== null && typeof value === "object" ? Object.entries(value).flatMap(([k, v]) => leaves(v, `${at}.${k}`)) : [[at, value]];
const copy = Object.fromEntries(LANGS.map((l) => [l, new Map(leaves(T[l]))]));
for (const a of LANGS)
  for (const b of LANGS) for (const key of copy[a].keys()) expect(copy[b].has(key), `copy: ${key} is in ${a} but not in ${b}`);
for (const l of LANGS) for (const [key, value] of copy[l]) expect(value !== "" || key.endsWith(".code"), `copy: ${l}${key} is empty`);

// ---------------------------------------------------------------- the changelog
const [english, turkish] = ["../CHANGELOG.md", "src/data/changelog.tr.md"].map((name) => versions(readFileSync(path.join(root, name), "utf8")));
advise(!RELEASE || english.some((v) => v.version === RELEASE), "CHANGELOG.md", `no notes for ${RELEASE}, the released version`);
for (const v of english) {
  const own = turkish.find((t) => t.version === v.version);
  const lack = own ? `${shape(own)} entries for ${v.version} where CHANGELOG.md has ${shape(v)}` : `no notes for ${v.version}`;
  advise(own && shape(own) === shape(v), "site/src/data/changelog.tr.md", `${lack}, so the Turkish page shows the English ones`);
}

// ---------------------------------------------------------------- the pages
const file = (url) => path.join(dist, decodeURIComponent(url.slice(BASE.length)), url.endsWith("/") ? "index.html" : "");
const attrs = (html, name) => [...html.matchAll(new RegExp(`\\s${name}="([^"]*)"`, "g"))].map((m) => m[1].replaceAll("&amp;", "&"));
const alternates = (html) =>
  Object.fromEntries([...html.matchAll(/<link rel="alternate" hreflang="([^"]+)" href="([^"]+)"/g)].map((m) => [m[1], new URL(m[2]).pathname]));
let pages = 0;
for (const page of PAGES)
  for (const lang of LANGS) {
    const url = page.path(lang);
    if (!existsSync(file(url))) {
      problems.push(`${url}: not built`);
      continue;
    }
    const html = readFileSync(file(url), "utf8");
    pages++;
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
for (const extra of [rootPath, `${BASE}/404.html`]) {
  expect(existsSync(file(extra)), `${extra}: not built`);
  pages++;
}

// ---------------------------------------------------------------- the link previews
// That the picture exists is checked with the links below.
for (const url of [rootPath, ...PAGES.flatMap((page) => LANGS.map((l) => page.path(l)))].filter((u) => existsSync(file(u)))) {
  const html = readFileSync(file(url), "utf8");
  const og = (name) => new RegExp(`<meta property="og:${name}" content="([^"]+)"`).exec(html)?.[1];
  for (const name of ["title", "description"]) expect(og(name), `${url}: no og:${name}`);
  expect(og("url") === ORIGIN + url, `${url}: og:url is ${og("url")}`);
  expect(og("image")?.startsWith(ORIGIN + rootPath), `${url}: og:image is ${og("image")}`);
}

// ---------------------------------------------------------------- the links
// Every address on this site must start with the path the site is served at and lead to a file. One
// without that path works at the root of a local server and breaks on GitHub Pages. Only addresses
// that are followed count: a file path in the notes of a version is just text.
const all = (text, pattern) => [...text.matchAll(pattern)].map((m) => m[1]);
const strings = (script) => all(script, /["'`]((?:https?:\/)?\/[^\s"'`]+)/g);
const addresses = {
  ".html": (html, here) => [
    ...["href", "src", "poster"]
      .flatMap((name) => attrs(html, name))
      .filter((ref) => /^[/#]/.test(ref))
      .map((ref) => (ref.startsWith("#") ? here + ref : ref)),
    ...attrs(html, "srcset").flatMap((set) => set.split(",").map((one) => one.trim().split(" ")[0])),
    ...all(html, /<(?:link|meta)\s[^>]*(?:href|content)="([^"]*)"/g),
    ...all(html, /<script[^>]*>([^]*?)<\/script>/g).flatMap(strings),
  ],
  ".css": (css) => all(css, /url\(["']?([^"')]+)/g),
  ".js": strings,
  ".xml": (xml) => [...all(xml, /<loc>([^<]*)/g), ...attrs(xml, "href")],
  ".txt": (txt) => all(txt, /^Sitemap: (.*)$/gm),
};
for (const name of readdirSync(dist, { recursive: true }).filter((n) => addresses[path.extname(n)])) {
  const found = addresses[path.extname(name)](readFileSync(path.join(dist, name), "utf8"), rootPath + name.replace(/index\.html$/, ""));
  for (const ref of new Set(found.map((a) => (a.startsWith(`${ORIGIN}/`) ? a.slice(ORIGIN.length) : a)))) {
    if (!/^\/([\w.-]|$)/.test(ref)) continue; // another site, or no address at all
    const [target, hash] = ref.split("#");
    if (!target.startsWith(rootPath)) problems.push(`${name}: ${ref} is outside ${rootPath}`);
    else if (!existsSync(file(target))) problems.push(`${name}: ${ref} does not exist`);
    else if (hash && !hash.startsWith("t=")) expect(attrs(readFileSync(file(target), "utf8"), "id").includes(hash), `${name}: ${ref} has no such section`);
  }
}

// ---------------------------------------------------------------- the release
for (const lang of LANGS.filter((l) => existsSync(file(homePath(l))))) {
  const offered = attrs(readFileSync(file(homePath(lang)), "utf8"), "href").filter((ref) => ref.includes("/releases/download/"));
  const expected = Object.values(DOWNLOADS);
  expect(offered.join() === expected.join(), `${homePath(lang)}: offers ${offered.join(", ") || "no download"}, not ${expected.join(", ") || "nothing, as no version is released"}`);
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

const inActions = process.env.GITHUB_ACTIONS === "true";
for (const [file, message] of warnings) console.log(inActions ? `::warning file=${file}::${message}` : `! ${file}: ${message}`);
if (problems.length) {
  console.error(problems.map((p) => `✗ ${p}`).join("\n"));
  process.exit(1);
}
console.log(`ok: ${pages} pages at ${ORIGIN}${rootPath} with ${RELEASE ?? "nothing"} released, ${copy.en.size} texts in ${LANGS.length} languages, ${AUDIENCES.length * LANGS.length} videos`);
