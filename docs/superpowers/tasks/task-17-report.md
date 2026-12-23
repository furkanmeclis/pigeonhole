# Task 17 report: MCP ergonomics + window behaviour

Branch feat/ui (worktree pigeonhole-ui). Commits (signed off, no AI attribution):
- 8f39f1b feat(sidecar): MCP ergonomics from the first field test (sections 1–4)
- 946a267 feat(app): native right-click menu in the webviews (section 7a)
- 9483229 fix(app): title-bar double-click restores the main window (section 7b)

## Section 5 (Keychain token, `mcp-stdio --agent`, cgo/purego): DROPPED
Per the coordinator's mid-task owner decision. Nothing of it was written to the tree (the keychain
package file write never ran; a throwaway cgo cross-compile probe in the scratchpad was deleted).
No Keychain item was created, read or deleted. Token snippets in UI/README are unchanged.
build-sidecar.sh / ci.yml / release.yml unchanged (still CGO_ENABLED=0), so actionlint was not needed.

## 1. One name for a chat
- `list_projects` members: `jid` → `chat` (kind, display_name kept). Events/history already used `chat`.
- `send_reaction`, `mark_read`, `get_media` take optional `chat` (all formats via parseChat). Order:
  message resolved first (foreign/missing id → "message not found", no existence leak); chat outside
  the agent's projects → "not permitted"; otherwise mismatch → `message_not_in_chat: …` (audit result denied).
- Every tool description ends with `Example: <tool> {json}`; instructions (en/tr) say
  "Use the `chat` value from list_projects as is." / "list_projects içindeki `chat` değerini olduğu gibi kullanın."
  plus how to resume with `since=<cursor>`.
## 2. Results say where they went
send_message/send_media → `{chat, message_id}`; send_reaction/mark_read → `{ok, chat, message_id}`
(canonical JID); get_media output also carries `chat`.
## 3. `since`
- open_monitor `since`: RFC 3339 time (strictly after) or a message id stored in one of the
  project's member chats (MessagePosition scoped by chat list → ids from other projects / non-allowed
  chats are `unknown_since`, same as unknown ids). Non-parseable text → `unknown_since`.
- Replay: store.MessagesAfter over the project's member chats (each mapped through Gate.Canonical +
  Gate.Projects), then each event re-checked with eventInProject (same gate as live). Newest 500
  (replayCap), oldest first; if more → `truncated: true`; `oldest_replayed_id` set whenever something
  was replayed. Timestamp older than retention (settings retention_messages_days) → `truncated: true`.
- Race: monitor opened BEFORE reading the DB; Hub.Prepend puts replay ahead of buffered live events
  and skips duplicates (chat+id+type) and, with include_own=false, own events. Output `replayed` = queued count.
- wait_for_messages returns `cursor` (last delivered id; kept per monitor in the hub, returned on
  empty waits too). Monitor-not-found error now: "monitor not found (closed, or expired after 10
  minutes idle); call open_monitor again with since=<cursor …> to resume …".
- Replay covers stored rows: messages and reactions. Edits/deletes are mutations of the target row,
  so they replay as the current state of that message (documented in tool description + README).
## 4. `include_own`
open_monitor `include_own` (default true); false sets monitor.Options{ExcludeOwn} → Publish and
Prepend skip from_me events (still stored/audited).
## 7. Window behaviour
- Right-click (app/src/contextMenu.ts): window-level bubble listener; skips events a component already
  preventDefault'ed. Editable text field → native Tauri menu (PredefinedMenuItem Cut/Copy/Paste/SelectAll,
  i18n `contextMenu.*` en/tr), read-only field or selected text → Copy/Select All, elsewhere: no menu in
  release, WebKit menu in dev (`import.meta.env.DEV`) so Inspect Element stays. Tray popover: only
  suppresses the browser menu (it has no menu permission / no text fields). Main capability already
  includes core:menu:default (allow-new/popup).
- Double-click (src-tauri/src/titlebar.rs): AppKit local event monitor (objc2/objc2-app-kit/block2,
  versions already in Cargo.lock via tao) on the main NSWindow only. Double-click (clickCount 2, down+up
  swallowed, acted on mouse-up) in the title bar but right of the traffic lights → reads
  AppleActionOnDoubleClick: Minimize → miniaturize, None → nothing, Maximize/Fill/unset → toggle between
  screen.visibleFrame and the saved previous frame (pure `toggle` fn, unit-tested: zoom→restore→zoom,
  rounding tolerance, no-saved-frame → 960×680 centred, resized-while-zoomed → zoom again).
  Owner's machine: key unset (macOS 27 default = Fill). Fill with tiling margins is approximated by
  visibleFrame (owner has EnableTiledWindowMargins=0, so identical). Popover has no title bar → unaffected.
  Root cause of AppKit not restoring was NOT proven (likely tiling restore for an accessory-policy app).

## Verification
- sidecar: gofmt clean, go vet ./..., go test -race -count=1 ./... all ok (new: ergonomics_test.go 7 tests,
  store replay_test.go, 3 hub tests; existing list_projects test switched to `chat`).
- app: tsc ok, vitest 34/34 (incl. 7 contextMenu tests and i18n parity), pnpm build ok.
- src-tauri (CARGO_TARGET_DIR=…/scratchpad/target-t17): cargo fmt --check, clippy --all-targets -D warnings,
  cargo test 23/23.
- scripts/build-sidecar.sh → app/src-tauri/binaries (gitignored): lipo "x86_64 arm64" universal.

## Live checks (demo home only, PIGEONHOLE_DEV_NO_KEYCHAIN=1)
- Seeded scratchpad/demo-home; ran the debug build (and a debug .app bundle) from target-t17. The owner's
  app was NOT running at that moment (no process, 47821/47822 free), so the demo sidecar took 47821/47822
  for a few minutes; both demo runs were stopped by their own PIDs. The demo sidecar sat in "waiting_qr"
  (unpaired, no account).
- Not completed: driving the window. computer-use cannot target the unbundled/accessory demo app, and
  synthetic CGEvent double-clicks posted to the PID were not interpreted as a title-bar double-click
  (the window moved/vanished like a drag to the real cursor, i.e. no evidence either way). So right-click
  menu and double-click toggle are verified by unit tests + build only. OWNER SHOULD CHECK: right-click
  in an input (Kes/Kopyala/Yapıştır/Tümünü Seç), right-click on empty area in a release-like build, and
  double-click title bar twice (fills, then restores position+size).
- Side effect: tauri-plugin-log of the demo runs wrote to the shared ~/Library/Logs/app.pigeonhole.desktop log.

## Concerns
- `jid`→`chat` is breaking for any existing agent prompt (accepted: unreleased).
- Prepend can push a buffer past 500 until the next Publish trims (then oldest are counted as dropped).
- since by id of an edit/revoke uses the target message's original timestamp, so it may replay more.

## Fix round 1
Commits: 088625e fix(sidecar): since replay: no duplicates, no lost late arrivals;
1e9bd51 fix(app): context menu and title-bar review fixes.

1. Duplicates: each monitor keeps `replayed map[evKey]expiry` (chat,id,type), filled by Prepend
   (newest ≤ ReplayDedupMax=500, TTL ReplayDedupTTL=60 s, expired keys pruned on each Prepend).
   Publish deletes a matching key and skips the event if not expired. Tests: Prepend(X)+Publish(X)
   once (a second publish is delivered), TTL expiry, set bounded at 500.
2. Late arrivals: id cursors now use rowid only (store.MessageRowID + MessagesAfterRow, ORDER BY
   rowid); RFC 3339 uses MessagesAfterTime (ts > T). Verified upserts and edits keep rowid
   (TestReplay_UpsertKeepsRowID). Only VACUUM INTO is used (source untouched), so no seq column
   needed. Tests: store late-arrival test + MCP TestErgo_SinceIDReplaysLateArrivals.
3. Replay cap: monitor.ReplayCap = 400 (BufferSize 500 − 100 margin), documented in the tool
   description and README; test ReplayCapLeavesRoomForLive (400 replayed + 99 live, no drop).
4. Prepend returns the queued events; `replayed` = len, `oldest_replayed_id` = first queued
   (test: own message filtered with include_own=false is not named).
5. Docs (open_monitor description + README): replay covers new messages and reactions only; edits
   and deletions of messages before since are not replayed; an edit/delete id resolves to the
   message's own row; >400 → truncated, use get_history.
6. contextMenu: popup in try/finally, then menu.close() and each item's close().
   Assumes popup resolves on dismissal (muda's macOS popup is modal); not verified live.
7. Password input: Paste + Select All only (read-only password: no menu). describeTarget.password.
8. titlebar: pure `takes_double_click(full_screen, clicks, in_title_bar)`; FullScreen style mask →
   event passes through. Unit tested.

Verification: gofmt clean; go vet ./...; go test -race -count=1 ./... all ok; tsc ok; vitest 35/35;
pnpm build ok; cargo fmt --check, clippy --all-targets -D warnings, cargo test 24/24
(CARGO_TARGET_DIR=…/target-t17). No live run in this round (no ports opened; nothing on 47821/47822).
