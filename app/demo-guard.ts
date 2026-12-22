// Screenshot builds (VITE_DEMO=1) fake a linked account and show a fixed fake agent token. They
// must never ship. The Tauri CLI sets TAURI_ENV_DEBUG=true for beforeDevCommand and for the
// beforeBuildCommand of `tauri build --debug`, and "false" for release builds. Anything else
// (a release build, or a plain `pnpm build` outside Tauri) refuses demo mode.
export function assertDemoAllowed(env: Record<string, string | undefined>): void {
  if (env.VITE_DEMO && env.TAURI_ENV_DEBUG !== "true") {
    throw new Error("VITE_DEMO is set but this is not a Tauri debug build; demo mode never ships in a release.");
  }
}
