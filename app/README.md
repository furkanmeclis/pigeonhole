# Pigeonhole app (Tauri 2 shell)

Menu-bar shell for the `pigeonholed` Go sidecar. The shell owns the sidecar lifecycle, the tray
icon/menu, the main window and the control token; all gateway logic lives in `sidecar/`.

## Layout

- `src/` — React + Vite frontend (placeholder until the real UI lands).
- `src-tauri/src/sidecar.rs` — Keychain token, spawn `pigeonholed serve`, ready line, restart
  with backoff (2→4→…→60 s, reset after 5 min healthy), SIGTERM + 5 s grace on exit.
- `src-tauri/src/control.rs` — control API client and `/api/events` SSE consumer.
- `src-tauri/src/tray.rs` — tray icon (4 template states) and menu.
- `src-tauri/icons/` — app icons (from `assets/brand/icon-1024.png` via `pnpm tauri icon`) and
  tray template PNGs (from `assets/brand/tray/*.svg`). See `assets/brand/README.md`.

## Develop

```sh
bash ../scripts/build-sidecar.sh      # builds src-tauri/binaries/pigeonholed-*
pnpm install
pnpm tauri dev                         # or: pnpm tauri build --debug --no-bundle
```

Test without touching your real data or Keychain (debug builds only):

```sh
PIGEONHOLE_HOME=/tmp/pigeonhole-test PIGEONHOLE_DEV_NO_KEYCHAIN=1 src-tauri/target/debug/pigeonhole
```

## Before the first release: set the updater public key

`plugins.updater.pubkey` in `src-tauri/tauri.conf.json` is `REPLACE_WITH_TAURI_UPDATER_PUBLIC_KEY`.
Generate a key pair with `pnpm tauri signer generate -w ~/.tauri/pigeonhole.key` and paste the
**public** key there. Keep the private key out of the repo; the release workflow reads it from
the `TAURI_SIGNING_PRIVATE_KEY` (and `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`) secrets. The update
endpoint already points to
`https://github.com/furkanmeclis/pigeonhole/releases/latest/download/latest.json`.
See `docs/RELEASING.md`.
