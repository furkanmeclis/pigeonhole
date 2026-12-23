## What and why

<!-- What does this change, and why? Link the issue: "Closes #123". -->

## How it was tested

<!-- Tests added or changed, and anything you checked by hand. -->

## Checklist

- [ ] Tests come first: new or changed behaviour has tests, including the denied path for gate, limit, kill-switch, audit, token or file-access changes.
- [ ] `gofmt -l .`, `go vet ./...` and `go test -race -count=1 ./...` pass in `sidecar/`.
- [ ] `cargo fmt --check`, `cargo clippy --all-targets -- -D warnings` and `cargo test` pass in `app/src-tauri/` (if touched).
- [ ] `pnpm build` passes in `app/` (if touched).
- [ ] No secrets, tokens, certificates or real personal data (phone numbers, names, message content) in code, tests, fixtures, logs or screenshots.
- [ ] Every commit is signed off (`git commit -s`) and follows Conventional Commits.
- [ ] `CHANGELOG.md` (Unreleased) and the README are updated if users will notice the change.
- [ ] I license this contribution under GPL-3.0-only, as described in [CONTRIBUTING.md](https://github.com/furkanmeclis/pigeonhole/blob/main/CONTRIBUTING.md#license-of-contributions).
