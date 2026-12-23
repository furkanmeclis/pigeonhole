// Clicks through the real app UI once per scenario and language and photographs every state.
//
//   node capture.mjs --dist <built app frontend> [--only developers,sales] [--lang tr,en]
//
// Output: .cache/shots/<scenario>/<lang>/NNN.jpg plus manifest.json, which lists each state with
// how long it stays on screen, where the cursor goes and which part of the window matters.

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
const ids = arg("only", IDS.join(",")).split(",");
const langs = arg("lang", "tr,en").split(",");
const VIEW = { width: 960, height: 700 };
const CLOCK = "2027-01-11T10:15:00+03:00";
const APPS = {
  "claude-code": { path: "/Users/ornek/.local/bin/claude", trust: "developer_id", signer: "Anthropic PBC", team_id: "Q6L2SF6YDW" },
  codex: { path: "/Users/ornek/.local/bin/codex", trust: "developer_id", signer: "OpenAI OpCo, LLC", team_id: "2DC432GLL2" },
  "claude-desktop": { path: "/Applications/Claude.app/Contents/MacOS/Claude", app: "/Applications/Claude.app", trust: "developer_id", signer: "Anthropic PBC", team_id: "Q6L2SF6YDW" },
};

const tr = async (lang) => {
  const raw = JSON.parse(await readFile(path.join(here, `../../app/src/i18n/locales/${lang}.json`), "utf8"));
  return (key, vars = {}) => {
    const s = key.split(".").reduce((o, k) => o?.[k], raw);
    if (typeof s !== "string") throw new Error(`no string ${key} in ${lang}`);
    return s.replace(/\{\{(\w+)\}\}/g, (_, k) => vars[k] ?? "");
  };
};

let onFail = async () => {};

async function capture(browser, id, lang) {
  const sc = SCENARIOS[id];
  const L = sc[lang];
  const t = await tr(lang);
  const out = path.join(here, ".cache/shots", id, lang);
  await rm(out, { recursive: true, force: true });
  await mkdir(out, { recursive: true });

  const groups = [L.group, ...personal[lang]].map((g, i) => ({ jid: `1203630000000000${10 + i}@g.us`, ...g }));
  const mock = await startMock({
    dist,
    seed: {
      lang,
      theme: "light",
      clock: CLOCK,
      groups,
      numbers: sc.contact ? { [sc.contact.phone.replace(/[^\d+]/g, "")]: sc.contact.name } : {},
      projects: (L.others ?? []).map((name, i) => ({ name, members: [{ kind: "group", jid: `1203630000000000${50 + i}@g.us`, pn: "", display_name: name, added_at: CLOCK }] })),
    },
  });
  const ctx = await browser.newContext({ viewport: VIEW, deviceScaleFactor: 2.5, colorScheme: "light", locale: lang === "tr" ? "tr-TR" : "en-GB", timezoneId: "Europe/Istanbul", reducedMotion: "reduce" });
  const page = await ctx.newPage();
  page.setDefaultTimeout(5000);
  page.on("pageerror", (e) => console.error(`${id}/${lang} page error:`, e.message));
  await page.clock.setFixedTime(new Date(CLOCK));
  await page.addInitScript(tauriStub, { port: mock.port, lang, theme: "light" });
  await page.goto(`${mock.origin}/#projects`);
  await page.evaluate(() => document.fonts.ready);

  onFail = async () => {
    await page.screenshot({ path: path.join(out, "error.jpg"), type: "jpeg" }).catch(() => {});
    await writeFile(path.join(out, "error.html"), await page.content()).catch(() => {});
  };

  const steps = { project: [], chats: [], connect: [], approve: [] };
  let cur = "project";
  let n = 0;
  const box = async (loc) => {
    const b = await loc.boundingBox();
    if (!b) throw new Error(`${id}/${lang}/${cur}: not visible: ${loc}`);
    return b;
  };
  /** One state: shown for `d` seconds; `aim` is where the cursor travels, `click` ends it. */
  const snap = async ({ d, aim = null, click = false, focus = null, tag = "" }) => {
    await page.waitForTimeout(tag === "type" ? 16 : 60);
    const file = `${String(n++).padStart(3, "0")}.jpg`;
    await page.screenshot({ path: path.join(out, file), type: "jpeg", quality: 95, animations: "disabled", caret: "hide" });
    let cursor = null;
    if (aim) {
      const b = await box(aim);
      cursor = { x: b.x + Math.min(b.width * 0.62, b.width - 6), y: b.y + b.height * 0.6 };
    }
    steps[cur].push({ file, d, cursor, click, focus: focus ? await box(focus) : null, tag });
  };
  const type = async (field, text, per = 0.055) => {
    for (const ch of text) {
      await field.press(ch === " " ? "Space" : ch).catch(() => field.pressSequentially(ch));
      await snap({ d: per, tag: "type" });
    }
  };
  const button = (name, root = page) => root.getByRole("button", { name, exact: true });
  const dialog = () => page.getByRole("dialog").last();

  // 1. project
  await button(t("projects.new")).first().waitFor();
  await snap({ d: 1.0, aim: button(t("projects.new")).first(), click: true, tag: "start" });
  await button(t("projects.new")).first().click();
  const name = dialog().getByRole("textbox").first();
  await name.waitFor();
  await snap({ d: 0.45, focus: dialog() });
  await name.focus();
  await type(name, L.project);
  await snap({ d: 0.7, aim: button(t("common.create"), dialog()), click: true, focus: dialog() });
  await button(t("common.create"), dialog()).click();
  await page.getByRole("heading", { name: L.project, level: 2 }).waitFor();
  await page.waitForTimeout(250);
  await snap({ d: 0.9, tag: "created" });

  // 2. chats
  cur = "chats";
  if (sc.add === "contact") {
    const phone = page.locator('input[type="tel"]');
    await snap({ d: 0.6, aim: phone, click: true });
    await phone.focus();
    await type(phone, sc.contact.phone, 0.045);
    await snap({ d: 0.55, aim: button(t("projects.check")), click: true });
    await button(t("projects.check")).click();
    const add = button(t("projects.addToProject", { project: L.project }));
    await add.waitFor();
    await snap({ d: 1.1, aim: add, click: true, tag: "checked" });
    await add.click();
    await page.getByText(sc.contact.name, { exact: true }).first().waitFor();
    await page.waitForTimeout(200);
    await snap({ d: 0.7, aim: button(t("projects.addGroup")), click: true });
  } else {
    await snap({ d: 0.8, aim: button(t("projects.addGroup")), click: true });
  }
  await button(t("projects.addGroup")).click();
  const row = dialog().getByRole("listitem").filter({ hasText: L.group.name });
  await row.waitFor();
  await snap({ d: 1.5, aim: button(t("common.add"), row), click: true, focus: dialog(), tag: "groups" });
  await button(t("common.add"), row).click();
  await row.getByText(t("projects.added")).waitFor();
  await snap({ d: 1.0, aim: button(t("common.done"), dialog()), click: true, focus: dialog(), tag: "added" });
  await button(t("common.done"), dialog()).click();
  await page.waitForTimeout(250);
  await snap({ d: 1.0, tag: "members" });

  // 3. connect
  cur = "connect";
  const nav = page.getByRole("navigation").getByRole("button", { name: t("nav.agents") });
  await snap({ d: 0.6, aim: nav, click: true });
  await nav.click();
  const open = button(t("connect.title"));
  await open.first().waitFor();
  await page.waitForTimeout(250);
  await snap({ d: 0.8, aim: open.first(), click: true });
  await open.first().click();
  const client = dialog().locator(".ph-client-row").filter({ has: page.getByText(sc.clientName, { exact: true }) });
  await client.waitFor();
  await snap({ d: 1.4, aim: button(t("connect.clients.connect"), client), click: true, focus: dialog(), tag: "clients" });
  await button(t("connect.clients.connect"), client).click();
  await dialog().getByText(t("connect.clients.added", { client: sc.clientName })).waitFor();
  await page.waitForTimeout(150);
  await snap({ d: 1.9, focus: dialog(), tag: "connected" });
  await page.keyboard.press("Escape");
  await page.waitForTimeout(250);

  // 4. approve
  cur = "approve";
  await snap({ d: 1.75, tag: "client" });
  const kind = sc.client === "claude-desktop" ? "device" : "oauth";
  mock.request({ kind, client_name: sc.clientName, code: "K7P-Q2M", process: APPS[sc.client] ?? { path: `/Applications/${sc.clientName}.app/Contents/MacOS/${sc.clientName}`, trust: "unknown" } });
  const review = button(t("connect.request.review")).first();
  await review.waitFor();
  await page.waitForTimeout(200);
  await snap({ d: 1.3, aim: review, click: true, tag: "card" });
  await review.click();
  const approve = button(t("connect.request.approve"), dialog());
  await approve.waitFor();
  await page.waitForTimeout(150);
  await snap({ d: 1.5, focus: dialog(), tag: "dialog" });
  const picker = dialog().getByLabel(t("agents.projects"), { exact: true });
  await picker.scrollIntoViewIfNeeded();
  await page.evaluate(() => {
    const b = document.querySelector(".ph-dialog-body");
    const s = [b, ...(b?.querySelectorAll("*") ?? [])].find((e) => e && e.scrollHeight > e.clientHeight + 4 && getComputedStyle(e).overflowY !== "visible");
    (s ?? b)?.scrollTo(0, 99999);
  });
  await snap({ d: 0.7, aim: picker, click: true, tag: "scrolled" });
  await picker.click();
  const opt = page.getByRole("option", { name: L.project });
  await opt.waitFor();
  await snap({ d: 0.7, aim: opt, click: true, tag: "options" });
  await opt.click();
  await page.keyboard.press("Escape");
  await page.waitForTimeout(150);
  if (!(await approve.isVisible())) throw new Error(`${id}/${lang}: Escape closed the approval dialog`);
  const sw = dialog().getByRole("switch", { name: t("agents.canWrite") });
  await snap({ d: 0.7, aim: sw, click: true, tag: "picked" });
  await sw.click();
  if (sc.expiry) {
    const label = dialog().locator("label").filter({ hasText: t("agents.expiry.label") });
    const sel = dialog().locator(`[id="${await label.getAttribute("for")}"]`);
    await snap({ d: 0.6, aim: sel, click: true });
    await sel.click();
    const o = page.getByRole("option", { name: t(`agents.expiry.choice.${sc.expiry}`), exact: true });
    await o.waitFor();
    await snap({ d: 0.7, aim: o, click: true, tag: "expiry" });
    await o.click();
    await page.waitForTimeout(150);
  }
  await snap({ d: 0.8, aim: approve, click: true, tag: "ready" });
  await approve.click();
  await page.getByText(t("connect.request.approved", { name: sc.agent })).first().waitFor();
  await page.waitForTimeout(200);
  await snap({ d: 1.2, tag: "approved" });

  await writeFile(path.join(out, "manifest.json"), JSON.stringify({ view: VIEW, steps }, null, 1));
  await ctx.close();
  await mock.close();
  console.log(`${id}/${lang}: ${n} states`);
}

const browser = await chrome();
try {
  for (const id of ids) for (const l of langs) await capture(browser, id, l);
} catch (e) {
  await onFail();
  throw e;
} finally {
  await browser.close();
}
