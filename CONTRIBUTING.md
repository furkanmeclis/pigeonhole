# Contributing to Pigeonhole

Thanks for helping. Pigeonhole guards access to people's private conversations, so the bar for
correctness and safety is high. Please read this whole page before opening a pull request.

By taking part you agree to follow the [Code of Conduct](CODE_OF_CONDUCT.md).

## Before you start

- **Bugs:** open an issue with the bug report form. Search existing issues first.
- **Features:** open a feature request and wait for a maintainer to agree before writing a large
  change. This avoids wasted work.
- **Security problems:** never open a public issue. Follow [SECURITY.md](SECURITY.md).
- **Privacy:** never paste real phone numbers, message content, names, tokens or QR codes into
  issues, pull requests, logs or test fixtures. Use made-up values such as `+15550100`.

## Project layout

| Path                 | What it is                                                         |
|----------------------|--------------------------------------------------------------------|
| `sidecar/`           | Go sidecar `pigeonholed`: WhatsApp client, permission gate, MCP server, control API, storage. All business logic lives here. |
| `app/`               | Tauri 2 shell (Rust) and the React UI. Thin: no business logic, no database access. |
| `scripts/`           | Build helpers, for example `build-sidecar.sh`.                     |
| `assets/brand/`      | Icon and brand assets.                                             |
| `docs/`              | Design notes and the release guide.                                |

## Development setup

You need macOS 13+, Xcode Command Line Tools, Go (version in `sidecar/go.mod`), Rust stable via
rustup, Node.js 22+ and pnpm.

```sh
rustup target add aarch64-apple-darwin x86_64-apple-darwin

# Build the sidecar into app/src-tauri/binaries/
bash scripts/build-sidecar.sh

# Run the app
cd app
pnpm install
pnpm tauri dev
```

To keep test data away from your real account data, point the sidecar at a scratch directory:
`PIGEONHOLE_HOME=/absolute/path/to/scratch`.

### Building on Windows

You need Windows 10 or 11 (x64), the Visual Studio 2022 Build Tools with the "Desktop
development with C++" workload, WebView2 (preinstalled on Windows 11), Go, Rust stable via
rustup (the default `x86_64-pc-windows-msvc` toolchain), Node.js 22+, pnpm and Git for Windows
(for Git Bash). From Git Bash:

```sh
# pigeonholed.exe for x64 and arm64 (cgo off) into app/src-tauri/binaries/
bash scripts/build-sidecar.sh          # detects Windows; `bash scripts/build-sidecar.sh windows` elsewhere

cd app
pnpm install
pnpm tauri dev
pnpm tauri build                       # NSIS installer under src-tauri/target/release/bundle/nsis/
```

Platform code lives behind build tags (`_windows.go`, `_unix.go`, `_darwin.go`) in the sidecar
and behind `#[cfg(windows)]` / `#[cfg(target_os = "macos")]` in the shell. Before pushing a
sidecar change from a Mac or Linux, also run `GOOS=windows go vet ./...`. `go test -race` on
Windows needs cgo, that is a gcc on `PATH` (the GitHub runner has MinGW).

### Demo data and screenshots

`sidecar/cmd/pigeonhole-demo-seed` fills an empty home with fake data: three projects, contacts
with `+90 555 000 00 1x` numbers, one fake group, two agents, about forty activity entries and a
few messages. It is a developer tool: it is not bundled with the app and `build-sidecar.sh` does
not build it.

```sh
export PIGEONHOLE_HOME="$(mktemp -d)"
(cd sidecar && go run ./cmd/pigeonhole-demo-seed)

# Debug build of the app. VITE_DEMO=1 shows a linked account, a placeholder QR code and a
# fixed fake agent token, so no real WhatsApp session or working token is involved. The build
# refuses VITE_DEMO outside `tauri build --debug`, and the release workflow checks it again.
(cd app && VITE_DEMO=1 pnpm tauri build --debug --no-bundle)

# Debug builds only: skip the Keychain and open the window at launch.
PIGEONHOLE_DEV_NO_KEYCHAIN=1 PIGEONHOLE_DEV_SHOW_WINDOW=1 \
  app/src-tauri/target/debug/pigeonhole

# Debug builds only: open the menu-bar popover at launch (top right of the screen).
# =1 lets it close on focus loss as usual; =pin keeps it open for screenshots.
PIGEONHOLE_DEV_NO_KEYCHAIN=1 PIGEONHOLE_DEV_SHOW_TRAY=pin \
  app/src-tauri/target/debug/pigeonhole
```

Screenshots in `screenshots/` use this data only. Never capture a real account.

## Tests come first

We use test-driven development. For every behaviour change:

1. Write a failing test that shows the bug or describes the new behaviour.
2. Make it pass with the smallest change.
3. Refactor with the tests green.

Changes to the permission gate, LID handling, rate limits, kill switch, audit log, token handling
or file access **must** include tests for both the allowed and the denied path. A pull request
that weakens one of these without a test will not be merged.

## Checks to run before pushing

Go (from `sidecar/`):

```sh
gofmt -l .                  # must print nothing
go vet ./...
go test -race -count=1 ./...
```

On a Mac, `PIGEONHOLE_KEYCHAIN_TEST=1 go test ./internal/keychain` also runs a round trip
through your login Keychain (a throwaway test item; macOS may ask for access). It is off by
default and in CI. On Windows the same test writes a throwaway entry to Windows Credential
Manager and runs by default; it skips itself when the vault cannot be written.

Rust (from `app/src-tauri/`, after building the sidecar and running `pnpm build` in `app/`):

```sh
cargo fmt --check
cargo clippy --all-targets -- -D warnings
cargo test
```

Frontend (from `app/`):

```sh
pnpm install --frozen-lockfile
pnpm build
```

CI runs the same checks. A pull request cannot be merged while CI fails.

## Commits

- Use [Conventional Commits](https://www.conventionalcommits.org/): `feat(sidecar): ...`,
  `fix(app): ...`, `docs: ...`, `test(gate): ...`, `chore(deps): ...`.
- Keep commits focused. One logical change per commit.
- **Sign off every commit** with the
  [Developer Certificate of Origin](https://developercertificate.org/):

  ```sh
  git commit -s -m "fix(gate): deny unknown LID in group reactions"
  ```

  This adds a `Signed-off-by: Your Name <you@example.com>` line. It certifies that you wrote the
  change, or otherwise have the right to submit it, under the terms below.

## Pull requests

- `main` is protected. Every change reaches it through a pull request. Direct pushes are
  blocked.
- A pull request can be merged only when:
  - all required CI checks (`sidecar`, `app`) pass,
  - a maintainer has approved it,
  - all review conversations are resolved,
  - the branch is up to date with `main`.
- Fill in the pull request template. Link the issue it closes.
- Update `CHANGELOG.md` under **Unreleased** for user-visible changes.
- Update the README when you change MCP tools, limits, defaults or setup steps.

## License of contributions

Pigeonhole is licensed under the [GNU General Public License, version 3 only](LICENSE)
(`GPL-3.0-only`). Contributions are accepted on the same terms (inbound = outbound):

1. **Same license.** You license your contribution under GPL-3.0-only, like the rest of the
   project. There is no contributor license agreement and no extra grant to the maintainer.
2. **You keep your copyright.** Your contribution stays yours; it is licensed, not transferred.
3. **You have the right to submit it.** The contribution is your own work, or you have permission
   to submit it under GPL-3.0-only, and it does not include code under a license that is
   incompatible with GPL-3.0-only.

Your `Signed-off-by` line on each commit certifies this under the
[Developer Certificate of Origin](https://developercertificate.org/).

## Questions

Open a [discussion or issue](https://github.com/furkanmeclis/pigeonhole/issues) on GitHub.
