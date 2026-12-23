import { LANGS, PAGES } from "../i18n/index.mjs";

export function GET({ site }) {
  const abs = (p) => new URL(p, site).href;
  const urls = PAGES.flatMap((page) =>
    LANGS.map((lang) => {
      const links = LANGS.map((l) => `    <xhtml:link rel="alternate" hreflang="${l}" href="${abs(page.path(l))}"/>`);
      return `  <url>\n    <loc>${abs(page.path(lang))}</loc>\n${links.join("\n")}\n  </url>`;
    }),
  );
  const xml = `<?xml version="1.0" encoding="UTF-8"?>\n<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">\n${urls.join("\n")}\n</urlset>\n`;
  return new Response(xml, { headers: { "Content-Type": "application/xml; charset=utf-8" } });
}
