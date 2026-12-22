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
| `sidecar/`           | Go sidecar `wagated`: WhatsApp client, permission gate, MCP server, control API, storage. All business logic lives here. |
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
`WAGATE_HOME=/absolute/path/to/scratch`.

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

Pigeonhole is source-available under the
[PolyForm Noncommercial License 1.0.0](LICENSE). The maintainer also offers separate commercial
licenses. To make that possible, contributions are accepted on these terms:

1. **Inbound = outbound.** You license your contribution to everyone under the same license as
   the project (PolyForm Noncommercial 1.0.0).
2. **Additional grant to the maintainer.** You also grant Furkan Meclis, the project maintainer,
   a perpetual, worldwide, non-exclusive, royalty-free, irrevocable license to use, copy, modify,
   distribute, sublicense and relicense your contribution under any other terms, including
   commercial licenses.
3. **You keep your copyright.** This is a license, not a transfer of ownership.
4. **You have the right to grant this.** The contribution is your own work, or you have
   permission to submit it on these terms, and it does not include code under a license that
   conflicts with them.

Your `Signed-off-by` line on each commit confirms that you agree to these terms. If you cannot
agree, please open an issue to discuss before contributing code.

## Questions

Open a [discussion or issue](https://github.com/furkanmeclis/pigeonhole/issues) on GitHub.
