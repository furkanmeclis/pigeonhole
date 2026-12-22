# WA Gate app (Tauri 2 shell)

Menu-bar shell for the `wagated` Go sidecar. The shell owns the sidecar lifecycle, the tray
icon/menu, the main window and the control token; all gateway logic lives in `sidecar/`.

## Layout

- `src/` — React + Vite frontend (placeholder until the real UI lands).
- `src-tauri/src/sidecar.rs` — Keychain token, spawn `wagated serve`, ready line, restart
  with backoff (2→4→…→60 s, reset after 5 min healthy), SIGTERM + 5 s grace on exit.
- `src-tauri/src/control.rs` — control API client and `/api/events` SSE consumer.
- `src-tauri/src/tray.rs` — tray icon (4 template states) and menu.
- `scripts/gen-icons.py` — regenerates tray PNGs and `icons/app-icon.png`.

## Develop

```sh
bash ../scripts/build-sidecar.sh      # builds src-tauri/binaries/wagated-*
pnpm install
pnpm tauri dev                         # or: pnpm tauri build --debug --no-bundle
```

Test without touching your real data or Keychain (debug builds only):

```sh
WAGATE_HOME=/tmp/wagate-test WAGATE_DEV_NO_KEYCHAIN=1 src-tauri/target/debug/wa-gate
```

## Before the first release: replace the updater placeholders

`src-tauri/tauri.conf.json` ships with placeholders that must be replaced:

- `plugins.updater.pubkey` = `REPLACE_WITH_TAURI_UPDATER_PUBLIC_KEY`. Generate a key pair with
  `pnpm tauri signer generate -w ~/.tauri/wagate.key` and paste the **public** key here. Keep
  the private key out of the repo; provide it at build time via `TAURI_SIGNING_PRIVATE_KEY`
  (and `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`).
- `plugins.updater.endpoints` = `https://example.invalid/wagate/latest.json`. Point it to
  where the release pipeline publishes the update manifest (e.g. a GitHub Releases
  `latest.json` URL).

`bundle.createUpdaterArtifacts` is `true`, so a bundled release build fails without the
signing key in the environment.
