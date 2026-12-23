// Photographs the real app UI for the website, in both languages and both themes.
//
//   node screens.mjs --dist <built app frontend> [--only flow-sales,masking] [--lang tr,en] [--theme light,dark]
//
// flow-<scenario> walks through the four setup steps and leaves one picture per step; the other
// names are single screens. Output: ../src/assets/screens/<name>.<lang>.<theme>.webp.
// All data is invented (see scenarios.mjs).

import { execFileSync } from "node:child_process";
import { mkdir, readFile, rm, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { chrome } from "./lib/chrome.mjs";
import { startMock, tauriStub } from "./mock/server.mjs";
import { IDS, SCENARIOS, personal } from "./scenarios.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const arg = (k, d) => {
  const i = process.argv.indexOf(`--${k}`);
  return i > 0 ? process.argv[i + 1] : d;
};
const dist = path.resolve(arg("dist", path.join(here, "../../app/dist")));
const only = arg("only", "").split(",").filter(Boolean);
const langs = arg("lang", "tr,en").split(",");
const themes = arg("theme", "light,dark").split(",");
const out = path.join(here, "../src/assets/screens");
const tmp = path.join(here, ".cache/screens");
await mkdir(out, { recursive: true });
await mkdir(tmp, { recursive: true });
const CLOCK = "2027-01-11T10:15:00+03:00";
const at = (min) => new Date(Date.parse(CLOCK) - min * 60_000).toISOString();

async function strings(lang) {
  const raw = JSON.parse(await readFile(path.join(here, `../../app/src/i18n/locales/${lang}.json`), "utf8"));
  return (key, vars = {}) => {
    const s = key.split(".").reduce((o, k) => o?.[k], raw);
    if (typeof s !== "string") throw new Error(`no string ${key} in ${lang}`);
    return s.replace(/\{\{(\w+)\}\}/g, (_, k) => vars[k] ?? "");
  };
}

const chat = "120363000000000010@g.us";
const APPS = {
  "claude-code": { path: "/Users/ornek/.local/bin/claude", trust: "developer_id", signer: "Anthropic PBC", team_id: "Q6L2SF6YDW" },
  codex: { path: "/Users/ornek/.local/bin/codex", trust: "developer_id", signer: "OpenAI OpCo, LLC", team_id: "2DC432GLL2" },
  "claude-desktop": { path: "/Applications/Claude.app/Contents/MacOS/Claude", app: "/Applications/Claude.app", trust: "developer_id", signer: "Anthropic PBC", team_id: "Q6L2SF6YDW" },
};

/** What the app holds for each single screen; everything else stays at the app's defaults. */
function seedFor(name, lang) {
  const L = SCENARIOS.developers[lang];
  const A = SCENARIOS.agencies[lang];
  const member = (n, i) => ({ kind: "group", jid: `1203630000000000${10 + i}@g.us`, pn: "", display_name: n, added_at: at(600) });
  const project = { id: "prj_dev", name: L.project, members: [member(L.group.name, 0)] };
  if (name === "activity")
    return {
      projects: [project],
      agents: [{ id: "agt_cc", name: "claude-code", can_write: true, project_ids: ["prj_dev"], client: "Claude Code" }],
      audit: [
        [0, "claude-code", "wait_for_messages", "prj_dev", "ok", "1 event"],
        [1, "claude-code", "send_message", chat, "ok", "94 chars"],
        [1, "claude-code", "send_attempt", chat, "attempt", "tool=send_message"],
        [4, "claude-code", "wait_for_messages", "prj_dev", "ok", "1 event"],
        [5, "claude-code", "open_monitor", "prj_dev", "ok", ""],
        [5, "claude-code", "list_projects", "", "ok", "1 project"],
        [5, "claude-code", "hello", "", "ok", "client=claude-code 2.1; purpose=Fix reported bugs"],
        [6, "kullanıcı", "agent.create", "agt_cc", "ok", "claude-code"],
        [8, "kullanıcı", "member.add", chat, "ok", "prj_dev"],
      ].map(([m, actor, action, target, result, detail]) => ({ ts: at(m), actor, action, target, result, detail })),
    };
  if (name === "projects")
    return {
      projects: [A.project, ...A.others].map((n, i) => ({ id: `prj_${i}`, name: n, members: [member(i ? n : A.group.name, i)] })),
      agents: [{ name: "cursor", can_write: true, project_ids: ["prj_0"], client: "Cursor" }],
    };
  if (name === "masking") return { projects: [project], masking: { enabled: true, projects: null, categories: ["iban", "tckn", "card"] } };
  if (name === "quiet")
    return {
      projects: [project],
      quiet: { enabled: true, mode: "allow", queue: true, days: Array.from({ length: 7 }, (_, i) => (i < 5 ? [{ from: "09:00", to: "18:00" }] : [])) },
      quietState: { enabled: true, mode: "allow", queue: true, open: true, until: "2027-01-11T18:00:00+03:00" },
    };
  if (name === "transcribe")
    return {
      projects: [project],
      transcribe: {
        config: { enabled: true, projects: null, language: "auto", max_seconds: 600, model: "small", model_path: "", whisper_path: "", ffmpeg_path: "", concurrency: 1, video: true, keyframes: false, keyframe_every_s: 5 },
        discovery: {
          whisper: { name: "whisper-cli", path: "/opt/homebrew/bin/whisper-cli", version: "1.8.2", found: true },
          ffmpeg: { name: "ffmpeg", path: "/opt/homebrew/bin/ffmpeg", version: "8.0", found: true },
          brew: true,
          install_command: "",
        },
        // The catalogue in sidecar/internal/ext/transcribe/models.go.
        models: [
          { id: "tiny", size: 77_691_713, speed: "fastest", quality: "basic", present: false, recommended: false },
          { id: "base", size: 147_951_465, speed: "fast", quality: "good", present: false, recommended: false },
          { id: "small", size: 487_601_967, speed: "medium", quality: "better", present: true, recommended: true },
          { id: "medium", size: 1_533_763_059, speed: "slow", quality: "best", present: false, recommended: false },
          { id: "large-v3-turbo", size: 1_624_555_275, speed: "medium", quality: "best", present: false, recommended: false },
        ],
        ram_bytes: 16e9,
        jobs: { running: 0, queued: 0 },
        download: null,
      },
    };
  throw new Error(`unknown screen ${name}`);
}

/** Where to cut a single screen, at the same scale for all of them. */
const clipFor = (page, name) =>
  page.evaluate((n) => {
    const pad = (r, p, max = 1e4) => ({ x: Math.round(r.left - p), y: Math.round(r.top - p), width: Math.round(r.width + 2 * p), height: Math.round(Math.min(r.height + 2 * p, max)) });
    if (n === "activity") return pad(document.querySelector("table").getBoundingClientRect(), 1);
    if (n === "masking" || n === "quiet") {
      const kids = [...document.querySelector("[data-clip]").children].filter((c) => c.getBoundingClientRect().width > 200);
      return pad(kids.at(-1).getBoundingClientRect(), 14, n === "quiet" ? 520 : 1e4);
    }
    if (n === "transcribe") return { x: 226, y: document.querySelector('[role="switch"]').getBoundingClientRect().top - 30, width: innerWidth - 230, height: 470 };
    return { x: 226, y: 78, width: innerWidth - 230, height: 410 };
  }, name);

const PAGE = { activity: "audit", projects: "projects", masking: "settings", quiet: "settings", transcribe: "extensions" };
const NAMES = [...IDS.map((id) => `flow-${id}`), ...Object.keys(PAGE)];

async function open(browser, { lang, theme, seed, hash, view }) {
  const mock = await startMock({ dist, seed: { lang, theme, clock: CLOCK, ...seed } });
  const ctx = await browser.newContext({ viewport: view, deviceScaleFactor: 2, colorScheme: theme, locale: lang === "tr" ? "tr-TR" : "en-GB", timezoneId: "Europe/Istanbul", reducedMotion: "reduce" });
  const page = await ctx.newPage();
  page.setDefaultTimeout(6000);
  page.on("pageerror", (e) => console.error(`${lang}/${theme} page error:`, e.message));
  await page.clock.setFixedTime(new Date(CLOCK));
  await page.addInitScript(tauriStub, { port: mock.port, lang, theme });
  await page.goto(`${mock.origin}/#${hash}`);
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(300);
  return { mock, page, close: async () => (await ctx.close(), mock.close()) };
}

async function save(page, file, clip) {
  await page.mouse.move(2, 2);
  await page.waitForTimeout(250);
  const png = path.join(tmp, `${file}.png`);
  await page.screenshot({ path: png, animations: "disabled", caret: "hide", clip });
  execFileSync("cwebp", ["-quiet", "-q", "84", "-m", "6", "-sharp_yuv", png, "-o", path.join(out, `${file}.webp`)]);
}

/** The four setup steps of one scenario, clicked through in order in one app session. */
async function flow(browser, id, lang, theme) {
  const t = await strings(lang);
  const sc = SCENARIOS[id];
  const L = sc[lang];
  const { mock, page, close } = await open(browser, {
    lang,
    theme,
    hash: "projects",
    view: { width: 960, height: 1100 },
    seed: {
      groups: [L.group, ...personal[lang]].map((g, i) => ({ jid: `1203630000000000${10 + i}@g.us`, ...g })),
      projects: (L.others ?? []).map((name, i) => ({ name, members: [{ kind: "group", jid: `1203630000000000${50 + i}@g.us`, pn: "", display_name: name, added_at: at(600) }] })),
    },
  });
  const button = (n, root = page) => root.getByRole("button", { name: n, exact: true });
  const dialog = () => page.getByRole("dialog").last();
  // A centred dialog can start between two pixels. Cut on whole ones, or the edge shows what is behind it.
  const box = async () => {
    const r = await dialog().boundingBox();
    const [x, y] = [r.x, r.y].map((v) => Math.ceil(v * 2) / 2);
    const [right, bottom] = [r.x + r.width, r.y + r.height].map((v) => Math.floor(v * 2) / 2);
    return { x, y, width: right - x, height: bottom - y };
  };
  const snap = async (step) => save(page, `flow-${id}-${step}.${lang}.${theme}`, await box());
  try {
    await button(t("projects.new")).first().click();
    await dialog().getByRole("textbox").first().fill(L.project);
    await snap("project");
    await button(t("common.create"), dialog()).click();

    await button(t("projects.addGroup")).click();
    const row = dialog().getByRole("listitem").filter({ hasText: L.group.name });
    await button(t("common.add"), row).click();
    await row.getByText(t("projects.added")).waitFor();
    await snap("chats");
    await button(t("common.done"), dialog()).click();

    await page.getByRole("navigation").getByRole("button", { name: t("nav.agents") }).click();
    await button(t("connect.title")).first().click();
    const client = dialog().locator(".ph-client-row").filter({ has: page.getByText(sc.clientName, { exact: true }) });
    await button(t("connect.clients.connect"), client).click();
    await dialog().getByText(t("connect.clients.added", { client: sc.clientName })).waitFor();
    await snap("connect");
    await page.keyboard.press("Escape");

    mock.request({ kind: sc.client === "claude-desktop" ? "device" : "oauth", client_name: sc.clientName, code: "K7P-Q2M", process: APPS[sc.client] ?? { path: `/Applications/${sc.clientName}.app/Contents/MacOS/${sc.clientName}`, trust: "unknown" } });
    await button(t("connect.request.review")).first().click();
    const picker = dialog().getByLabel(t("agents.projects"), { exact: true });
    await picker.click();
    await page.getByRole("option", { name: L.project }).click();
    await page.keyboard.press("Escape");
    await dialog().getByRole("switch", { name: t("agents.canWrite") }).click();
    if (sc.expiry) {
      const label = dialog().locator("label").filter({ hasText: t("agents.expiry.label") });
      await dialog().locator(`[id="${await label.first().getAttribute("for")}"]`).click();
      await page.getByRole("option", { name: t(`agents.expiry.choice.${sc.expiry}`), exact: true }).click();
    }
    await snap("approve");
  } finally {
    await close();
  }
}

async function single(browser, name, lang, theme) {
  const t = await strings(lang);
  const { page, close } = await open(browser, { lang, theme, hash: PAGE[name], seed: seedFor(name, lang), view: name === "activity" ? { width: 1180, height: 760 } : { width: 960, height: 700 } });
  try {
    if (name === "transcribe") await page.getByRole("switch").first().waitFor();
    if (name === "masking" || name === "quiet") {
      const h = page.getByRole("heading", { name: t(name === "masking" ? "settings.privacy.title" : "settings.quiet.title"), exact: true }).first();
      await h.waitFor();
      await h.evaluate((n) => {
        n.scrollIntoView({ block: "start" });
        let p = n.parentElement;
        while (p && p.scrollHeight <= p.clientHeight + 4) p = p.parentElement;
        p?.scrollBy(0, -28);
        let g = n;
        while (g && (g.getBoundingClientRect().width < 600 || g.children.length < 2)) g = g.parentElement;
        g.dataset.clip = "";
      });
    }
    await save(page, `${name}.${lang}.${theme}`, await clipFor(page, name));
  } finally {
    await close();
  }
}

const browser = await chrome();
const jobs = (only.length ? only : NAMES).flatMap((n) => langs.flatMap((l) => themes.map((th) => [n, l, th])));
await Promise.all(Array.from({ length: 4 }, async () => {
  for (let j = jobs.shift(); j; j = jobs.shift()) {
    const [name, lang, theme] = j;
    try {
      await (name.startsWith("flow-") ? flow(browser, name.slice(5), lang, theme) : single(browser, name, lang, theme));
    } catch (e) {
      console.error(`${name}/${lang}/${theme}: ${e.message.split("\n")[0]}`);
      process.exitCode = 1;
    }
  }
}));
await browser.close();
