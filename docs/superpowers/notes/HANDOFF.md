# Handoff: continuing work in the cloud (22.12.2026)

Branch to work on: `wip/task18-oauth` (based on `feat/ui`, which is based on `feat/v1`).

## Hard rules from the maintainer

- Do NOT merge anything into `main`, do NOT merge or close PRs, do NOT create tags, do NOT run or
  trigger the release workflow, do NOT publish a release. The maintainer does all of that later,
  locally, together with the local session.
- No AI attribution anywhere: no `Co-Authored-By` lines, no "Generated with" lines, no AI mention
  in commit messages, PR titles/bodies or comments. Commit author email:
  `71632315+furkanmeclis@users.noreply.github.com`. Sign off commits (`-s`).
- No force-push. Never commit secrets (`.p12`, `.p8`, `.env`, keys, tokens).
- Do not start 0.0.2 (`docs/superpowers/plans/2026-12-22-extensions.md`) until the maintainer says so.

## Where things stand

- Task 17 (MCP ergonomics, right-click menu, title-bar double-click): done, reviewed clean.
- Task 18 (OAuth owner-approval connect flow): implemented, fix round 1 reviewed. Fix round 2 is
  unfinished in the WIP commit `wip(oauth): signature verification round 2 (unfinished)`.
  Remaining findings (see `docs/superpowers/tasks/task-18-report.md` and the ledger):
  - N1 (Important): `peerproc_darwin.go` checks signatures with a NULL requirement, so a
    self-signed binary looks "signed by <any name>". Use `anchor apple generic` /
    `anchor apple` requirements; report a trust enum
    (`developer_id` | `apple_system` | `untrusted_signature` | `unsigned` | `unknown`).
  - N2 (Important): Apple-signed interpreters/shells (curl, osascript, python3, perl, sh, bash, zsh…)
    must show as "macOS system tool: can be driven by any script"; always show the executable path;
    never present a signature as approval advice. en/tr key parity.
  - N3–N5 (Minor): status cookie once per request or rotate on reload; delete the legacy
    single-slot Keychain item (fake keychain in tests only); NULL checks, address-aware socket
    matching, audit-token lookup or documented PID race.
- After Task 18: final whole-branch review, then fixes. Local-only checks (real WhatsApp account,
  macOS tray, notifications, Keychain) are done later by the maintainer with the local session.

## Context

- Ledger: `docs/superpowers/notes/2026-12-22-progress-ledger.md`
- Layout notes: `docs/superpowers/notes/2026-12-22-context.md`
- Field test: `docs/superpowers/notes/2026-12-22-field-test.md`
- Task briefs and reports: `docs/superpowers/tasks/`
