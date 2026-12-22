# Task 17: MCP ergonomics from the first field test

Source: owner's first real-account field test (Claude Code over HTTP MCP, one-person project).
Everything worked; these are the fixes the test asked for. Binding decisions below.

## 1. One name for a chat: `chat`
- `list_projects` member objects: rename `jid` → `chat` (keep `kind`, `display_name`). Same field
  name everywhere a chat is returned (events, history items, monitor events, hello if it lists chats).
- Every tool that targets a chat takes `chat`. Accept the same formats everywhere (E.164 with/without
  +, `@s.whatsapp.net`, `@g.us`, `@lid`).
- `send_reaction`: add OPTIONAL `chat`. If given, it must match the chat the message_id belongs to,
  else error `message_not_in_chat`. If omitted, resolve from the message as today.
- Every tool description gets one short example call (JSON args) — e.g.
  `send_message {"chat":"+905321234567","text":"Hi","reply_to":"3EB0…"}`.
- Server instructions (both languages) mention: "Use the `chat` value from list_projects as is."

## 2. Results say where they went
- `send_message`, `send_media`, `send_reaction`, `mark_read` results include `chat` (canonical JID
  form, same as list_projects) and the `message_id` acted on / created.

## 3. No lost events between monitors: `since`
- `open_monitor` gets OPTIONAL `since`: either a message id previously seen by this agent or an
  RFC 3339 timestamp. On open, events stored after that point for chats in the monitor's project are
  queued first (from the messages table, through the SAME gate/scope as live events — never chats
  outside the project), oldest first, capped (e.g. 500; if more, set `truncated: true` and the
  oldest replayed id so the agent can call get_history).
- Unknown message id → error `unknown_since`. Timestamp older than retention → replay what exists,
  `truncated: true`.
- Monitor idle-expiry error/response must say how to resume (`since` with the last event id).
  Every event already carries its id and timestamp; make sure `wait_for_messages` returns a
  `cursor` (last event id) the agent can pass back.
- Reactions/edits/deletes: replay only if they are stored; otherwise document that replay covers
  messages only.

## 4. Own messages: `include_own`
- `open_monitor` OPTIONAL `include_own` (bool, default true — owner reads own messages by design).
  When false, events with `from_me: true` are not delivered to that monitor (still stored/audited).

## 5. Token never on a command line
- On agent creation the token is also stored in the login Keychain by the SIDECAR binary
  (`pigeonholed`), service `app.pigeonhole.desktop.agent`, account = agent id, label
  "Pigeonhole agent <name>". Because the same executable creates and later reads the item, macOS
  does not prompt. Revoke deletes the item. Agent rename keeps the account (id).
- `pigeonholed mcp-stdio --agent <name-or-id>` reads the token from that Keychain item (falls back
  to `PIGEONHOLE_AGENT_TOKEN` env if the item is missing; never accepts the token as an argument).
- Keychain access from Go: the sidecar is built with `CGO_ENABLED=0` today. Either enable cgo for
  darwin in `scripts/build-sidecar.sh` + CI (arm64 and x86_64, then lipo) and use a maintained
  binding, or call Security.framework through purego without cgo. Your call; justify in the report.
  Release signing (hardened runtime) must still work: no extra entitlements needed for the login
  keychain generic items.
- UI Agents page / AgentToken / onboarding snippets:
  - Claude Code: `claude mcp add pigeonhole -- "<app>/Contents/MacOS/pigeonholed" mcp-stdio --agent <name>` (stdio, no token).
  - Claude Desktop: stdio JSON with `"args": ["mcp-stdio","--agent","<name>"]`, no env token.
  - Generic HTTP clients (Codex, OpenCode…): show the token once as today, with a note to store it
    in an env var and reference it (e.g. `${PIGEONHOLE_TOKEN}` where the client supports expansion).
  - README "Quick start" updated the same way.
- Demo mode: fake token rule unchanged; the Keychain write must not happen for the demo seed.

## 6. Out of scope here
- Approval / dry-run send mode (owner decides separately).

## Tests (TDD)
- mcpserver: list_projects returns `chat`; send_* results carry `chat`; send_reaction with
  mismatching chat → `message_not_in_chat`; open_monitor `since` replays only in-scope chats
  (seed a non-project chat and a non-allowed chat — must not appear), cap + truncated, unknown id
  error, timestamp form; `include_own=false` filters from_me; wait_for_messages returns cursor.
- Keychain store: interface + fake in tests; one darwin-only integration test behind a build tag
  or env that creates/reads/deletes a throwaway item.
- cmd mcp-stdio: `--agent` resolves name→id; missing item + no env → clear error, exit non-zero.

## 7. Window behaviour (owner report, main window)
- Right-click: the owner wants right-click to work normally ("propagate"). Make the webview's
  context menu behave like a native Mac app: in text inputs/textareas and on selected text, a
  context menu with Cut / Copy / Paste / Select All (localized en/tr) works; elsewhere no browser
  menu items like Reload / Inspect Element in release builds (keep devtools in debug only). Do not
  swallow right-click events that components (e.g. table rows) might use.
- Double-click on the title bar area zooms the window (fills the screen, not full-screen), but a
  second double-click does not restore it. Make double-click toggle zoom/restore exactly like a
  native macOS window (respect the user's "Double-click a window's title bar to" system setting if
  practical; at minimum toggle maximize ↔ previous size and position). Applies to any custom drag
  region; check the tray popover is not affected (it must not zoom).
- Verify live with a DEMO home only (see constraints) and note results in the report.
