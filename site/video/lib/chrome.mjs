// Uses the installed Google Chrome through playwright-core (no bundled browser download).
// PLAYWRIGHT_CORE may point at a playwright-core package; otherwise the global CLI's copy is used.

import { execFileSync } from "node:child_process";
import { createRequire } from "node:module";
import path from "node:path";

const require = createRequire(import.meta.url);

function load() {
  if (process.env.PLAYWRIGHT_CORE) return require(process.env.PLAYWRIGHT_CORE);
  try {
    return require("playwright-core");
  } catch {
    const root = execFileSync("npm", ["root", "-g"], { encoding: "utf8" }).trim();
    return require(path.join(root, "@playwright/cli/node_modules/playwright-core"));
  }
}

export const chrome = (opts = {}) => load().chromium.launch({ channel: "chrome", headless: true, ...opts });
