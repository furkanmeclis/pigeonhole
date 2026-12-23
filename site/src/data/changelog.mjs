// Reads the changelog: CHANGELOG.md at the top of the repository, and changelog.tr.md next to this
// file, its Turkish. Both have the shape docs/RELEASING.md asks for, with the highlights first.
import { rich } from "../i18n/index.mjs";
import { RELEASE } from "./release.mjs";

const unwrap = (s) => s.replace(/\s+/g, " ").trim();

/** The public versions, newest first. Notes for a version that is not out yet stay out. */
export function released(markdown) {
  const versions = markdown
    .replace(/^\[.+?\]: .*$/gm, "") // the link addresses at the end of the file
    .split(/^## /m)
    .slice(1)
    .map((part) => {
      const [head, ...sections] = part.split(/^### /m);
      const [heading, ...intro] = head.split("\n");
      const [version, date] = heading.replace(/[[\]]/g, "").split(" - ");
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
  const newest = versions.findIndex((v) => v.version === RELEASE);
  if (newest < 0) throw new Error(`The changelog has no notes for ${RELEASE}.`);
  return versions.slice(newest);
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
