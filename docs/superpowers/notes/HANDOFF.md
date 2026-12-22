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

## Update from the cloud session (22.12.2026, evening)

- Branch to continue from: `feat/extensions`, which includes everything below. PR #3 (draft, CI only) targets
  `wip/task18-oauth`; PR #2 (draft, CI only) targets `feat/v1`. Both are green on macOS CI. Nothing was merged or
  tagged, and no release was made.
- Task 18 fix round 2 (N1–N5) is done. The final whole-branch review was done and fixed: sender-checked edits and
  revokes, a cross-process refresh lock, fail-closed gate reload, per-chat message lookup, SHA-pinned workflow
  actions, reserved agent names, and the daily send window saved after each send.
- New owner setting: "kill switch also blocks reading" (`kill_blocks_reading`), off by default.
- Owner decision: the extensions (plan Tasks 1–11, all done, reviewed and fixed) ship IN 0.0.1. There is no 0.0.2
  bump.
- Owner checks still needed on the Mac:
  - real-account OAuth (a curl request should show as "macOS system tool")
  - `PIGEONHOLE_KEYCHAIN_TEST=1 go test ./internal/keychain`
  - the Extensions page: file chooser, brew.sh link, real model download, "Test with a sample"
  - a real voice note and video end to end, with the tray line
  - the right-click menu and title-bar double-click from Task 17
- After that, per the owner: final approval, then merge into main, tag v0.0.1 and run the release workflow.
- Added later (owner request): sensitive-data masking (off by default). It masks IBAN, TCKN and card numbers
  (optionally phone and email) in what agents receive; storage keeps the originals. It went through a leak review and
  the bypasses it found were fixed. Masking and keyword alerts are CORE features, not extensions: they live in
  Settings → Privacy and Settings → Alerts. Owner check on the Mac: Settings → Privacy, then a test message with an
  IBAN in an enabled project.

## Update: quiet hours, time-limited access, activity report (22.12.2026, night)

Three more core features (not extensions), all in 0.0.1 on `feat/extensions`. Code and wording are
platform-neutral ("tray"); nothing uses a macOS-only API.

- C. Quiet hours (Settings → Quiet hours, off by default): weekly schedule in local time, allow/block mode,
  refusal with the reopening time or an optional send queue (re-checked at send time, kept across restarts, 72 h
  expiry, 20 per agent / 100 in all, cancellable, audited without content). `hello` reports `quiet_hours`; the tray
  shows "Quiet hours until …". Migration 006.
- D. Time-limited agent access: duration picker in the approve dialog (window and tray popover) and the manual token
  dialog; Agents page shows the time left and changes it. Expired credentials are refused at once; a timer and a
  startup check revoke the agent, close its monitors, drop its queued sends and audit `agent.expire`. Migration 007.
- E. Activity report (Report page, tray line, optional end-of-day notification): counts from the audit log only.
  `GET /api/report`; audit `ts` index (migration 008); Activity log can be opened filtered by actor, action or chat.
  The UI components (cards, SVG `BarChart`, `ph-chart*` / `ph-report-cards` CSS) are ready for the design pass.
- Owner checks on a real machine:
  - Quiet hours: set a block range that covers now, ask an agent to send (refused with the time), turn on the queue,
    send again, wait for the range to end and see it delivered; cancel one from Settings; the tray line.
  - Time limit: approve a client with "1 hour" or a custom time a few minutes ahead, watch it disconnect and show
    "Expired" on time; restart the app with an agent whose limit passed while it was closed.
  - Report: the numbers against the Activity log for a day of real use; the chart; "Show activity" links; Copy as
    CSV; the end-of-day notification (enable it for a time a minute ahead).
