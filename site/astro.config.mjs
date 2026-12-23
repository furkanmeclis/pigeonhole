import { defineConfig } from "astro/config";

// Canonical and hreflang links need an absolute address. On Vercel it comes from the
// project's own environment; SITE_URL overrides it (for example once there is a domain).
const host = process.env.VERCEL_PROJECT_PRODUCTION_URL ?? process.env.VERCEL_URL;

export default defineConfig({
  site: process.env.SITE_URL ?? (host ? `https://${host}` : "http://localhost:4321"),
  output: "static",
  trailingSlash: "always",
  build: { format: "directory", inlineStylesheets: "never" },
  devToolbar: { enabled: false },
});
