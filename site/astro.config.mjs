import { defineConfig } from "astro/config";
import { BASE, ORIGIN } from "./src/data/site.mjs";

export default defineConfig({
  site: ORIGIN,
  base: BASE || "/",
  output: "static",
  trailingSlash: "always",
  build: { format: "directory", inlineStylesheets: "never" },
  devToolbar: { enabled: false },
});
