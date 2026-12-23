// Reads the changelog: CHANGELOG.md at the top of the repository, and changelog.tr.md next to this
// file, its Turkish. Both have the shape docs/RELEASING.md asks for, with the highlights first.
import { rich } from "../i18n/index.mjs";
import { RELEASE } from "./release.mjs";

const unwrap = (s) => s.replace(/\s+/g, " ").trim();

/** Every version in a changelog, newest first. Changes that have no version yet are left out. */
export const versions = (markdown) =>
  markdown
    .replace(/^\[.+?\]: .*$/gm, "") // the link addresses at the end of the file
    .split(/^## /m)
    .flatMap((part) => {
      const [head, ...sections] = part.split(/^### /m);
      const [heading, ...intro] = head.split("\n");
      const [, version, date] = /^\[?(\d[^\]\s]*)\]?(?: - (\d{4}-\d\d-\d\d))?/.exec(heading) ?? [];
      if (!version) return [];
      return {
        version,
        date,
        intro: unwrap(intro.join(" ")),
        sections: sections.map((section) => {
          const [title, ...entries] = section.split(/^ *- /m).map(unwrap);
          return { title, entries };
        }),
      };
    });

/** How many entries each section of a version has: "6 + 33". */
export const shape = (version) => version.sections.map((s) => s.entries.length).join(" + ");

const isNewer = (a, b) => a.localeCompare(b, "en", { numeric: true }) > 0;

/**
 * The versions a page lists: the released ones, newest first. `own` is the changelog in the page's
 * language. A version it lacks, or has with entries missing, comes with its English notes, so a
 * release never waits for a translation.
 */
export function released(english, own) {
  const translations = versions(own);
  return versions(english)
    .filter((v) => RELEASE && !isNewer(v.version, RELEASE))
    .map((v) => {
      const translation = translations.find((t) => t.version === v.version);
      const translated = Boolean(translation) && shape(translation) === shape(v);
      return { ...(translated ? translation : v), date: v.date, translated };
    });
}

const inline = (s) =>
  rich(s)
    .replace(/\*\*(.+?)\*\*/g, "<b>$1</b>")
    .replace(/\[([^\]]+)\]\((https:\/\/[^)\s]+)\)/g, '<a href="$2">$1</a>');

/** One entry as HTML. "Topic (where): text" gets its topic in bold, so a long list can be scanned. */
export function entry(text) {
  const [, topic, rest] = /^((?:[^(:.]|\([^)]*\))+?)((?: \([^)]*\))?: .*)$/.exec(text) ?? [text, "", text];
  return (topic && `<b>${inline(topic)}</b>`) + inline(rest);
}
