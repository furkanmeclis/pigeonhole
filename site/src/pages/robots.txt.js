import { asset } from "../data/site.mjs";

export function GET({ site }) {
  return new Response(`User-agent: *\nAllow: /\n\nSitemap: ${new URL(asset("sitemap.xml"), site).href}\n`, { headers: { "Content-Type": "text/plain; charset=utf-8" } });
}
