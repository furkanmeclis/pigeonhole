// Where the site is served. The Pages workflow passes the address in SITE_URL, for example
// https://furkanmeclis.github.io/pigeonhole. Without it the site is at the root of a local server.
const address = new URL(process.env.SITE_URL || "http://localhost:4321");

export const ORIGIN = address.origin;

/** What comes before every path: "/pigeonhole" on GitHub Pages, nothing at the root of a domain. */
export const BASE = address.pathname.replace(/\/$/, "");

/** The path of a file in public/. */
export const asset = (name) => `${BASE}/${name}`;
