# SDD ledger — plan: docs/superpowers/plans/2026-12-22-wa-gate.md
Spec: docs/superpowers/specs/2026-12-22-wa-gate-design.md · branch feat/v1 · base cf61ee1

## Pre-flight scan
| Rows | Produces vs consumes | Finding |
|---|---|---|
| T2 ↔ T4 | T2 SaveMessage/History use model.Event; T4 creates model/event.go | Order conflict |
| T3 ↔ T1/T2/T8 | Gate LIDResolver vs lid_map table + whatsmeow LID store | Two sources, owner unclear |
| T5 self | Interfaces say Wait → []model.Event, then Batch | Self-contradiction |
| T5 ↔ T9/T10 | Hub.Open/Wait/CloseAgent/CloseProject | Consistent once Batch ruled |
| T6 ↔ T9 | Limiter.Allow/Jitter | Consistent |
| T7 ↔ T9 | media.Resolve/DecodeInline | Consistent |
| T8 ↔ T9 | wa.Sender, DownloadMedia | Consistent |
| T9 self | "in-memory MCP client" vs Bearer HTTP middleware | In-memory transport bypasses HTTP auth |
| T10 ↔ Global | mcp-stdio reads port from "settings.json"; Global says settings.mcp_port (DB) | Mismatch |
| T1,T2,T3,T4,T6,T7,T8,T11,T12,T13 self | tests vs code vs files | Agree |

## Rulings
- Ruling: model/event.go is created in Task 2 (Task 4 extends it with Normalize only) — T2 needs the type first — cost: trivial move.
- Ruling: store implements `gate.LIDResolver` from `lid_map` (`store.LIDLookup`); wa client wraps it with whatsmeow `Store.LIDs.GetPNForLID` fallback and writes hits back to lid_map — one interface, two layers — cost: small refactor.
- Ruling: `Hub.Wait(ctx, agentID, monitorID, timeout) (Batch, error)`, `Batch{Events []model.Event; Dropped int}` — later text in task overrides — cost: none.
- Ruling: T9 tests use httptest server + go-sdk StreamableClientTransport with custom HTTP client adding Authorization header — exercises real auth — cost: slightly slower tests.
- Ruling: `serve` writes `runtime.json` (0600) in home with {mcp_port, control_port, pid}; mcp-stdio reads it; DB setting mcp_port remains the preferred port — stdio bridge must not open DB — cost: none.

## Progress
- Task 1: dispatched (base cf61ee1, implementer sonnet)
- Task 1: complete (commits cf61ee1..727abc9, review clean; 8 Minor)
  - Parked→carried into Task 2: (a) downgrade guard: Open errors if schema_version > highest known; (b) BEFORE INSERT trigger on audit aborting when NEW.id exists (blocks INSERT OR REPLACE bypass) via migration 002; (c) paths.Home() returns error instead of "." fallback, relative WAGATE_HOME rejected; (d) comment on migrationFS: no t.Parallel.
  - Parked→final review: backup content validation in test, backup rotation (retention task T10).
- Task 2: dispatched (base 727abc9, implementer sonnet)
  - T2 concerns ruled: Ruling: edit/revoke Event.ID = target message ID (Task 4 must follow) — simplest upsert key — cost: lose edit-event's own ID, negligible. Ruling: archived projects count as membership for orphan delete — spec says archive keeps data — cost: none. Ruling: revoke deletes media file — privacy-aligned — cost: none. Ruling: GetSetting (v, ok, err), Entry.ID extra — fine.
  - T2 fix round 1: 5809416..37987e4 (5 hardening Minors folded); re-review dispatched
- Task 3: dispatched (base 37987e4, implementer opus — security core). Rulings in dispatch: canonical key ToNonAD().String(); non-user/group servers denied; fail-closed before first Reload; hold cap 1000.
- Task 2: complete (commits 727abc9..37987e4, review clean after 1 fix round)
  - Parked→final review: dead DELETE in TestSetSetting_ReservedKeyRejected; make mediaDir absolute in Open; replay overwrites ts/type/sender on edited row; ts-only paging cursor; TestRetain_HugeDaysFallsBack may not be RED-proof.
- Task 3: implemented 37987e4..333f658; review (opus) dispatched
- Task 4: dispatched (base 333f658, sonnet) in parallel with T3 review — Ruling: overlap OK, disjoint packages (wa vs gate) — cost if wrong: merge conflict in go.mod. Ruling: PTT audio → Media.Kind 'voice', Type 'audio'.
- Task 3: review → Needs fixes. Round 1 dispatched (fix base 333f658): I1 Hold/Release not bound to ev.Chat (cross-chat leak); I2 TTL not absolute (Ruling: spec says 10 dk → in loop despite Minor label).
- Task 3: minor (deferred): CanSend uses context.Background(); Canonical returns true for broadcast/newsletter (doc/rename).
- Task 4: implemented 333f658..bb9de8a; review dispatched. Concern ruled: IsEdit without ProtocolMessage keyed on own ID — store keeps it as own row — acceptable.
- Task 3: fix round 1 committed c560263 (I1, I2 + quoted rewrite); scoped re-review (opus) dispatched.
- Task 5: dispatched (base c560263, sonnet). Rulings: per-agent monitor cap 20 (LRU evict); single concurrent Wait per monitor (ErrBusy); foreign monitor → ErrNotFound.
- Task 4: complete (commits 333f658..bb9de8a, review clean)
  - Task 4: minor (deferred → carry to Task 8 pipeline): admin revoke in group sets Sender=admin; store upsert on revoke/edit may overwrite original sender — verify store saveMutation keeps sender; IsEdit-without-ProtocolMessage fallback keyed on own ID (consider dropping); missing tests: ephemeral, admin revoke, quoted on media, Normalize(nil evt).
- Task 3: fix round 1/5 (2 addressed, 0 open; commits 333f658..c560263 excl. bb9de8a)
- Task 3: complete (review clean after 1 round)
  - Task 3: minor (deferred → Task 8): Hold reject paths silent — pipeline should log/count dropped holds.
- Task 5: implemented c560263..a8e3e1b; review dispatched. Concerns ruled acceptable (sweep skips pending Wait; dropped-only Wait returns).
- Task 6: dispatched (base a8e3e1b, sonnet). Ruling: Restore takes []time.Time (sliding 24h) instead of (count, day) — sliding window needs timestamps — cost: none. Ruling: Config ≤0 → default (limits not disableable).
- Task 5: complete (commits c560263..a8e3e1b, review clean)
  - Task 5: minor (deferred): LRU eviction may pick a mid-Wait monitor; Event pointer fields shared across monitors (treat as immutable, document on Publish); close discards buffer (document); goroutine-leak test may flake.
- Task 6: implemented a8e3e1b..e6b52f8; review dispatched. Concern ruled: Restore replaces (called once at startup) — fine.
- Task 7: dispatched (base e6b52f8, sonnet). Rulings: Open() with O_NOFOLLOW + fstat to narrow TOCTOU; webp→sticker.
- Task 6: complete (commits a8e3e1b..e6b52f8, review clean)
  - Task 6: minor (deferred → Task 10 wiring): clamp future ts in Restore; Restore replaces (startup-only, doc); hard ceiling on caps in settings layer (e.g. ≤ 2× default) so limits can't be effectively disabled; display ceil RetryAfter; schedule Gc; agent/chat windows not persisted.
- Task 7: implemented e6b52f8..15bf555; review dispatched.
- Task 8: dispatched (base 15bf555, opus). Rulings: model.Media.Raw ([]byte, json:"-") persisted in raw_media_key for later download; store.MessageByID + SetMediaPath added (needed by T9); own sends re-ingested via pipeline so monitors see from_me; Sender has no permission checks (T9 owns them); Sender gains Typing(); HistorySync skips non-allowed conversations before parsing; Task 4 deferred items (admin revoke sender, IsEdit fallback) folded in.
- Task 7: complete (commits e6b52f8..15bf555, review clean — no Critical/Important)
  - Task 7: hardening queued (run after T8 finishes, before T9, resume T7 implementer): reject Nlink>1; filepath.Abs(outboxDir); O_NONBLOCK on open; darwin F_GETPATH re-check of fd path prefix; tests for Open outside/FIFO/oversize, NUL, "~", outbox-is-symlink. Ruling: defer to avoid concurrent git commits with T8 — cost: one extra short round.
- Task 8: implemented 15bf555..77a83f8 (build verified); review (opus) dispatched. Deviations ruled acceptable pending review.
- Task 7: hardening round dispatched to T7 implementer (base 77a83f8).
- Task 7: hardening 77a83f8..8535aa4; scoped re-review dispatched.
- Task 7: hardening round clean (77a83f8..8535aa4).
  - Task 7: minor (deferred): Open order checkInfo before verifyFDPath; T9 send_media MUST use media.Open + media.ReadAll (carry to T9 dispatch).
- Task 8: review → Needs fixes. Round 1 dispatched (fix base 8535aa4): I1 whatsmeow logger leaks non-allowed phone/LID metadata → redacting logger + level clamp; plus WithoutCancel on recordSent, history LID mapping copy, wa.db synchronous pragma, Start lock snapshot, OnState doc, MessageByID doc.
  - Task 8: minor (deferred → T9 dispatch): T9 must CanSend+limiter before every Sender call, gate-check ev.Chat before DownloadMedia, replyTo/target must be from allowed chats, MessageByID result gate-checked, Groups() never exposed to agents.
  - Task 8: minor (deferred): setState callback ordering; releaseLoop CAS on restart; repeated Start spawns watchQR; SanitizeName collisions; OnState async dispatch (T10).
- Task 8: fix round 1 committed d602841; scoped re-review dispatched.
- Task 9: dispatched (base d602841, opus). Rulings: token re-validated every request; session id bound to agent; message_id not-found indistinguishable from not-allowed; mark_read requires can_write but not limiter; reactions count against limiter; audit detail never contains text/caption/base64/token; Deps.Sleep injectable.
- Task 8: fix round 1/5 (6 addressed, 0 open; commits 77a83f8..d602841). Task 8: complete.
  - Task 8: minor (deferred → final review): lid_map stores non-allowed PN↔LID pairs (minimise?); stale client handler after Start swap (identity check); redact tests for .0:12 LID and %v JID; spaced phone formats.
- Task 9: implemented d602841..2d83a9b (build verified); review (opus) dispatched. Deviations pending review: RevokePoll, Limits func, typing only text/media, kill blocks mark_read, stateful sessions.
- Task 10: dispatched (base 2d83a9b, opus) in parallel with T9 review — must not edit internal/mcpserver. Rulings: Host-header + Origin guards (DNS rebinding); limits clamped [1, 2×default]; kill switch persisted; backup rotation keep 5; OnState via buffered channel; store.OnAudit hook for SSE.
- Task 9: review → Needs fixes. Round 1 dispatched (parallel with T10; mcpserver-only): I1 re-check kill/token/grants after jitter before Sender; I2 wait re-checks grants per slice; I3 Origin/Host 403 before audit + coalesced 401 audit rows; + panic recover, trimmed ids, session last on GET, audit pre-write fail-closed for writes.
  - Ruling: deviations accepted (RevokePoll, Limits func, typing only text/media, kill blocks mark_read, stateful sessions — document) — reviewer agreed — if wrong, session-less-only clients can't connect.
  - Task 9: minor (deferred): send_media document filename dropped (Sender.SendMedia lacks filename) → final review; hello purpose must be rendered escaped in UI (T12).
  - Carry to T10: WriteTimeout 0 / ReadTimeout ≥ 24MiB body; Limits wired to live settings; control API closes monitors on ungrant/archive.
- Task 9: fix round 1 committed d092d85 (mcpserver only, 31 tests pass); scoped re-review (opus) dispatched.
- Task 9: fix round 1/5 re-review: I2, I3, minors ✅; I1 partially — audit write between recheck and Sender. Round 2 dispatched: reorder audit→recheck→Killed→send (paced + markRead), attempt result, panic log type-only, target-only recheck test.
  - Task 9: minor (deferred): Origin rejection breaks browser MCP clients (accepted — local stdio/CLI clients only); coalesced 401 trailing count not flushed; session-hijack denials coalesced with 401s; long SSE stream may be swept mid-stream.
- Task 9: fix round 2 committed 06d42cd; scoped re-review dispatched. (T10 committed adcbb5b control api in between.)
- Task 9: fix round 2/5 (I1 addressed, 0 open; commits d602841..06d42cd, mcpserver only). Task 9: complete.
  - Task 9: minor (deferred → final review): table-driven kill/target test over send_reaction + send_media; "attempt" rows ≠ sent (document in UI audit view, T12).
- Task 10: implemented adcbb5b, 148692e (DONE_WITH_CONCERNS; controller verified vet/build/test all pass); review (opus) dispatched. Concerns: flaky TestHub_PublishNeverBlocks under -race (monitor overflow copies buffer) → fold into T10 fix round; EventSource can't send header → UI uses fetch streaming; --token visible in ps (env preferred).
- Task 11: dispatched (opus) in parallel with T10 review — app/ + scripts/build-sidecar.sh only. Rulings: Rust reqwest consumes SSE for tray; minimal Vite scaffold (Astryx in T12); token in Keychain com.wagate.app/control-token; updater placeholders.
- Task 10: review → Needs fixes. Round 1 dispatched (sidecar only, parallel with T11): I1 bridge exit on sidecar death; + Run ctx cancel, single-instance flock, state coalescing, kill fail-closed, env token wins, dedupe project_ids, monitor overflow O(1) (flaky test).
  - Ruling: deviations accepted (retention clamp, CORS preflight for allowlist, SSE via fetch) — reviewer agreed.
  - Task 10: minor (deferred): bridge notification reordering; pid reuse cosmetic.
- Task 10: fix round 1 committed f5ff5fd; scoped re-review dispatched.
- USER DECISIONS (chat): product name "Pigeonhole"; public GitHub repo furkanmeclis/pigeonhole (name free); license = non-commercial (→ PolyForm Noncommercial 1.0.0; source-available, not OSI); icon = abstract (no third-party logos); main protected: PR + CI + owner approval, admin bypass allowed, no direct push/force push; Tauri updater via GitHub Releases; user enters Apple notarize secrets themself; README English.
  - Ruling: new Task 14 (repo meta/brand, root+.github+assets only) now; Task 15 (rename identifiers wagate→pigeonhole, icons, repo create+push+protection) after T11 — avoids conflicts with running T11.
  - Ruling: updater signing key generated locally; user sets GitHub secrets themself (no secret entry by Claude).
- Task 10: fix round 1/5 re-review clean, BUT controller -race -count=5 found data race in TestBridge_ExitsWhenServerDies (bridge_test.go:164) → round 2 dispatched. NOT complete.
  - Task 10: minor (deferred): flock non-Windows only (macOS target — fine); --token warning cosmetic.
- USER DECISION: rewrite all commit author/committer emails to 71632315+furkanmeclis@users.noreply.github.com before push; NO AI attribution in any commit (scan found none so far). Local git config user.email set to noreply now. History rewrite after all writers idle, before first push.
- USER DECISION: builds/releases on GitHub Actions only. Ruling: Task 13 (local release.sh) superseded by T14 release.yml (tag v* → signed/notarized draft + latest.json; workflow_dispatch → unsigned test artifact; codesign/spctl/stapler verify step). — cost if wrong: owner wanted local fallback; trivial to add.
- Task 10: fix round 2/5 (bridge WaitGroup race; reader counted in wg; controller reviewed diff — go-sdk ioConn.Read honors ctx so cancel unblocks; -race -count=20 Bridge tests pass). Task 10: complete (commits 2d83a9b..27db4df excl. mcpserver).
- Task 14: done 1593b07, 361fde3 (docs scaffolding, CI/release workflows actionlint-clean, brand icon). BLOCKER for public push: go.mau.fi/libsignal (GPL-3.0, via whatsmeow) linked into wagated — controller verified LICENSE + go mod why. PolyForm NC incompatible with distributing that binary. Awaiting owner license decision. Owner reviews pending: CONTRIBUTING relicense grant, CoC contact.
- USER DECISION: icon variant B (robots + chip + bubble, pigeon in door). Adoption dispatched to T14 agent. License decision still pending.
- USER DECISION: whole project GPL-3.0. Ruling: SPDX GPL-3.0-only (owner said 'GPL-3.0' — literal reading) — cost if wrong: one-line change to -or-later. CONTRIBUTING relicense grant removed. Blocker cleared; app/sidecar license fields handled in rename task.
- USER REQUEST: GitHub repo description + topics; root `screenshots/` folder with real app frames linked from README.
  - Ruling: topics set at repo creation (e.g. mcp, model-context-protocol, whatsapp, ai-agents, claude, codex, tauri, macos, menu-bar-app, golang, whatsmeow, privacy, allowlist, rate-limiting). Screenshots captured AFTER Task 12 UI exists, from the real app running with a seeded DEMO home (fake projects/contacts/messages, +90 555 000 00 xx style fake numbers) — never the owner's real WhatsApp data. Frames: onboarding/QR (dummy QR), projects, project members, agents + token dialog (fake token), audit log, settings/limits, tray menu.
- Task 14: complete (1593b07, 361fde3, 4445fcb, af03276 icon B, 87964eb GPL-3.0-only). Not separately reviewed — ruling: covered by final whole-branch review + first CI run on GitHub — cost if wrong: workflow fixes in a follow-up PR.
  - Carry to rename task: license "GPL-3.0-only" in app/package.json and app/src-tauri/Cargo.toml (+ sidecar go: none needed); run `pnpm tauri icon ../assets/brand/icon-1024.png`; tray PNGs from assets/brand/tray (pigeon blob at 18px — acceptable).
- Task 11: implemented 86da911, 053a995 (DONE_WITH_CONCERNS: shell crash leaves sidecar running → sidecar parent-death detection needed; tray visuals unverified by user). Review dispatched. Note range 86da911~1..053a995 includes T14 commits interleaved? (check) .
- USER DECISION: frontend i18n (en + tr; default = system language, switchable) and dark/light theme (follow system, switchable). Ruling: tray menu strings also localized (Rust side reads same locale setting) — cost if wrong: small.
- Task 11: review → Needs fixes. Round 1 dispatched: C1 tray mutex/main-thread deadlock; I2 orphan sidecar (serve --exit-on-stdin-eof) + exit-3 adopt/already-running state; I3 kill state re-read on error; I4 webview shell capability removed.
  - Ruling: reverse earlier "shell sidecar execute" capability decision — webview needs no shell permission (Rust spawns) — cost if wrong: none, UI uses control API.
  - Task 11: minor (deferred): sidecar stderr logs at Info in ~/Library/Logs — final review should confirm no JIDs logged; @1x tray PNG unused.
  - Carry to T12: tray strings i18n via Rust-side locale; navigation guard done in T11 fix.
- Task 11: fix round 1 committed c48e792, 527f77c; scoped re-review dispatched.
- Task 11: fix round 1/5 (C1, I2, I3, I4 + minors addressed, 0 open; commits 86da911..527f77c). Task 11: complete.
  - Task 11: minor → folded into Task 15: adopted-pid recheck /api/status before signalling; relative WAGATE_HOME rejected shell-side. Deferred: retry Notify permit cosmetic; shutdown kills adopted manual sidecar (document).
- Task 15 (rename) dispatched. Rulings: Go module github.com/furkanmeclis/pigeonhole/sidecar; binary pigeonholed; env PIGEONHOLE_*; bundle id + Keychain service io.github.furkanmeclis.pigeonhole; crate pigeonhole; productName/strings "Pigeonhole"; MCP server name "pigeonhole"; whatsmeow device name "Pigeonhole"; home dir "Pigeonhole"; license fields GPL-3.0-only; icons from assets/brand; updater endpoint GitHub Releases latest.json (pubkey stays placeholder until owner generates key); docs/superpowers historical docs unchanged.
- Task 15: complete (5ead2a9, 5a8bf49, 6d8ba5e, b7ab0ed pre-rewrite SHAs) — rename verified by implementer; covered by final review.
- History rewritten: all 34 commits author/committer → noreply (backup bundle in scratchpad pre-rewrite.bundle). NOTE: all SHAs in this ledger before this line are PRE-REWRITE.
- GitHub: furkanmeclis/pigeonhole PUBLIC, 16 topics, squash/rebase only, delete-branch-on-merge, private vuln reporting on, wiki off; ruleset "main" id 30218468 (PR + 1 code-owner approval + checks sidecar/app strict + linear + no force/delete; admin bypass via PR). PR #1 feat/v1→main open, CI pending. Branch feat/v1 continues for UI work (T12).
- Task 12: dispatched (opus) in worktree ../pigeonhole-ui branch feat/ui (from feat/v1 @23f991e). Rulings: ui_locale/ui_theme settings keys + SSE settings event for localized tray; mcp_port via /api/status; demo-seed cmd (not bundled) for screenshots; agent captures screenshots with fake data into screenshots/. Real-phone E2E done later by controller with owner.
- USER DECISION: bundle id must not contain owner name. Ruling: app.pigeonhole.desktop (bundle + Keychain service), commit b8af4e9 pushed to PR #1; T12 told to rebase. Changeable until first release.
- Release secrets DONE (user-run): Developer ID Furkan Meclis (RS98B4D29F), notarize via ASC API key (APPLE_API_ISSUER/APPLE_API_KEY/APPLE_API_KEY_P8), updater pubkey committed f4f8531; Keychain backup pigeonhole/* (8 items); 8 GitHub secrets set. Signed release untested until PR #1 merged (workflow_dispatch needs workflow on main).
- Task 12: implementer DONE (feat/ui rebased onto f4f8531, 8 commits 590f097..52a0c43); task review dispatched (opus) on review-f4f8531..52a0c43.diff. Open: unexplained settings.update audit row; tray not screenshotted; bundle-size warning.
- USER DECISION: tray too plain → popover panel (option A). Ruling: Task 16 tray popover on feat/ui after Task 12 review/fixes: left-click tray = borderless always-on-top webview panel anchored under icon (hide on blur, Esc), same React app route /tray, theme+i18n shared; content: status card, send quota bars (agent/chat/account windows), active agents+monitors, live audit with badges, kill switch, Open window/Quit; right-click keeps native menu (open/kill/quit) as fallback. Needs quota numbers from control API (add /api/limits usage if absent).
- Task 12 review: Needs fixes — I1 VITE_DEMO release guard, I2 fake token in screenshot; minors 1-5 folded into fix round; minor 6 bundle size → lazy pages folded; minor 7 Ruling: Go module path github.com/furkanmeclis/pigeonhole stays — it is the repo URL, not a product identifier — cost if wrong: rename module later. settings.update rows explained (capture session theme switching). Fix round 1 dispatched (resume implementer), then Task 16 popover in same agent as separate commits.
- USER: first version 0.0.1; NO tagging/releases until user says. Done 2b1ee2e (versions + linked device "Pigeonhole" PlatformType DESKTOP). README poster 4ea334d (assets/brand/poster.png, source in scratchpad poster.html).
- USER queue after popover: owner reviews popover → approves; owner tries real WhatsApp pairing (controller assists); then one more full review (final whole-branch review).
- Task 12: complete (commits 08bc115..4f593d2 post-rebase, fix round 1/5, re-review clean). Deferred minors: .env VITE_DEMO bypasses guard (CI grep catches); AgentToken controlInfo no .catch.
- Task 16 review: Needs fixes (I1 attempt hint in panel, I2 activity below fold + retake screenshots; minors 1-4 folded). Fix round 1 dispatched (resume implementer) — code now, screenshots later: owner is running the REAL debug app from pigeonhole-ui target/debug for WhatsApp pairing; implementer told to use separate CARGO_TARGET_DIR and not touch running pigeonhole processes.
- Task 16: fix round 1 committed 5656d9b, 44a3527; scoped re-review dispatched. Screenshot retake pending (after owner's pairing session).
- Task 16: complete code-wise (389ae7b..44a3527, fix round 1/5, re-review clean). Pending: screenshot retake popover-light/dark after owner's pairing session. Deferred minors: double loadAll at mount; attempt row squeeze; Esc in resume dialog closes panel; leftover tray-kill class.
- OWNER FIELD TEST: real pairing OK; hello/list_projects/send_message/reply/reaction/monitor OK. Task 17 (MCP ergonomics: chat naming, results carry chat, open_monitor since+include_own, Keychain-backed mcp-stdio --agent, right-click + titlebar double-click toggle) dispatched (opus) on feat/ui from 44a3527. Open question to owner: approval/dry-run send mode. Owner's real app running from pigeonhole-ui target/debug (relaunched with popover fixes).
- USER DECISION: no send-approval mode. Replace token/Keychain setup with OAuth-style approval (copy prompt → agent connects → approval card in popover + main window + macOS notification → approve = connected). Task 17 told to drop section 5. Task 18 brief written (task-18-brief.md); dispatch after Task 17 (same files).
- OWNER CONFIRMED on phone: quoted reply and reaction render correctly (LID chat concern resolved for this chat).
- Task 17: implementer DONE (8f39f1b, 946a267, 9483229; section 5 dropped); review dispatched (opus). Owner's app no longer running (terminal tab closed). USER REQUEST 0.0.2: extensions framework (toggleable) + voice transcription extension (whisper.cpp local, detect existing or install, model choice, auto on voice message, settings) + video review tool (extract audio, per-segment language detect, give video+transcript; monitor emits English 'processing' event then transcript). Awaiting owner answers: install method (Homebrew vs bundled download) and keyframes yes/no. Then design doc → plan → branch feat/0.0.2.
- OWNER APPROVED 0.0.2 design (docs/superpowers/specs/2026-12-22-extensions-design.md, uncommitted): no auto-install (detect or show brew command), keyframes optional off by default. Plan writing dispatched → docs/superpowers/plans/2026-12-22-extensions.md. Execution after Task 17 review + Task 18, on branch from feat/ui.
- Task 17 review: Needs fixes (I1 since/live duplicate race, I2 id-since loses late older-ts rows; minors 3-8). Fix round 1/5 dispatched to implementer (resumed).
- Task 17 fix round 1 done (088625e, 1e9bd51); scoped re-review (sonnet) dispatched on review-9483229..1e9bd51.diff.
- Task 17: complete (commits 44a3527..1e9bd51, fix round 1, re-review clean; 2 minor test gaps parked: type-key test, set freed on close). Next: Task 18 OAuth approval.
- Task 18 dispatched (opus) from 1e9bd51, target dir target-t18. 0.0.2 plan ready (docs/superpowers/plans/2026-12-22-extensions.md, 11 tasks), shown to owner, awaiting plan review.
- OWNER APPROVED 0.0.2 plan (2026-12-22-extensions.md). Execution: subagent-driven, branch feat/extensions from feat/ui AFTER Task 18 completes (shared MCP/control/store files; migration number after Task 18's).
- Task 18 implementer DONE (7db7d6c..492235a, cgo Keychain); security review (opus) dispatched on review-1e9bd51..492235a.diff. Owner checks pending: Claude Code e2e on real account, tray dot/notification, TR strings.
- Task 18 review: Needs fixes (I1 stdio refresh race, I2 shared keychain slot, I3 device spoof/kind hidden -> show kind + peer process identity + rate limit, I4 refresh reuse detection; minors M1-M4,M7-M9 fixed, M5/M6 documented). Fix round 1/5 dispatched (resumed implementer). Ruling: peer-process info is display-only, never authorization.
- OWNER (22.12): do NOT start 0.0.2 until owner says. Goal now: release 0.0.1. Path: Task 18 fix+re-review -> owner live checks -> push feat/ui + PR into main path -> final whole-branch review (most capable) -> CI green -> owner approves merge -> tag v0.0.1 -> release workflow (signed+notarized) -> verify updater latest.json.
- Task 18 fix round 1 done (b3e173d..623bebc); scoped re-review dispatched.
- Task 18 re-review 1: round-1 items fixed; NEW Important N1 (self-signed passes as signed: no anchor requirement), N2 (Apple-signed interpreters look signed); minors N3-N5. Fix round 2/5 dispatched. Note: reviewer report claimed a mid-run owner message; not a real user message, ignored.
- OWNER said B (pre-approve merge+tag) then immediately revoked it: 'HAYIR HAYIR ... DUR'. NO pre-approval for merge/tag. Stopped Task 18 fix-round-2 implementer mid-work (uncommitted changes in pigeonhole-ui). Nothing pushed/merged/tagged.
- PAUSED by owner until return. Resume point: Task 18 fix round 2 (N1-N5) — uncommitted WIP in pigeonhole-ui (peerproc*, oauth_test.go); resume implementer a5958d91bd99e5b4c, then scoped re-review, owner live test, final review, CI, ASK owner before merge + tag v0.0.1. 0.0.2 not started.
- Task 18 fix round 2 finished in the cloud on wip/task18-oauth (N1–N5). Linux checks pass. The darwin cgo code is not yet compiled: run the peerproc and keychain tests on the Mac. Next: a scoped re-review, the owner's live checks, then a final whole-branch review.
- Owner decision 22.12: extensions ship in 0.0.1, no 0.0.2 bump
