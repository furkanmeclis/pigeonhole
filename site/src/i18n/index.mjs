import { BASE } from "../data/site.mjs";
import en from "./en.mjs";
import tr from "./tr.mjs";

export const LANGS = ["tr", "en"];
export const T = { tr, en };

/** The five audiences in the order the site shows them, each with its brand colour. */
export const AUDIENCES = ["developers", "sales", "support", "shops", "agencies"];
export const ACCENT = { developers: "blue", sales: "amber", support: "mint", shops: "coral", agencies: "blue" };

export const rootPath = `${BASE}/`;
export const homePath = (lang) => `${rootPath}${lang}/`;
export const audiencePath = (lang, id) => `${homePath(lang)}${T[lang].audiences[id].slug}/`;
export const changelogPath = (lang) => `${homePath(lang)}${T[lang].changelog.slug}/`;

/** Every page of the site, with its address in each language. */
export const PAGES = [
  { id: "home", path: homePath },
  ...AUDIENCES.map((id) => ({ id, path: (lang) => audiencePath(lang, id) })),
  { id: "changelog", path: changelogPath },
];

export const fill = (s, vars) => s.replace(/\{(\w+)\}/g, (_, k) => String(vars[k]));

const escape = (s) => s.replace(/[&<>"]/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;" })[c]);

/** Copy to HTML: `code` is the only markup the texts use. */
export const rich = (s) => escape(s).replace(/`([^`]+)`/g, "<code>$1</code>");
