# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.0.3] - 2026-12-25

### Highlights

- The window and the menu-bar panel no longer stop responding after Pigeonhole has run for hours.
- WhatsApp reconnects within seconds after a change of network, and by itself after a start without one.
- Claude Desktop and other clients on the stdio bridge stay connected when Pigeonhole restarts.
- An agent that waits for your approval is told so, with the code to compare.
- Restart Claude Desktop once after this update, so that it uses the new bridge.
- Coming from 0.0.1: you cannot go back afterwards, and on Windows you need the installer below.

### Changed

- While a connection through the stdio bridge waits for approval, the agent is told so, with the code to
  compare, and carries on once it is approved. The client used to get no answer until it gave up.
- Requests from the stdio bridge show their code in the app too.

### Fixed

- The stdio bridge (Claude Desktop) reconnects by itself after Pigeonhole restarts or the session was
  idle for an hour. It used to stop until the client was restarted. A call that was cut off is reported
  and not repeated.
- A call that the client cancelled is no longer logged as a failed tool.
- After a change of network, WhatsApp reconnects within seconds. It used to notice the dead connection
  only after about 3 minutes, and waited longer and longer between attempts while offline.
- Pigeonhole started without a network connects by itself once there is one.
- After running for hours, the window could stay on the loading screen and the menu-bar panel could stop
  updating until a restart. An event stream that went silent, for example while the window was in the
  background, kept its connection open, and a few of these used up every connection the interface may open.

## [0.0.2] - 2026-12-23

### Highlights

- Add contacts by WhatsApp username, also when they hide their phone number.
- Agents resume a monitor without repeats or gaps, or follow a project with `pigeonholed watch`.
- macOS: the menu-bar panel is shown again if it opens without being drawn, and *Open at login* is
  listed as Pigeonhole.
- A later release can require an update, and an older version opened on newer data says so.
- This update changes the database: you cannot go back to 0.0.1 afterwards.
- Windows: 0.0.1 cannot install this update itself. Download the installer below and run it.

### Added

- Contacts can be added by WhatsApp username, also when they hide their phone number. If the account asks
  for a username key, the app asks for it too.
- Required updates: a release can set the oldest version that may still run, with a reason. Older
  installs stop, disconnect agents and show the reason and the update until it is installed.
- The Updates page and the install dialog say when an update changes the database, so that you cannot go
  back to the installed version.
- An older version started on data from a newer one says so and offers the update. It used to stay on
  "Starting Pigeonhole…".
- `get_history` says when nothing older of a chat is stored (`no_older_stored`) and points to
  `fetch_history` when that may bring more.
- `open_monitor` returns a `cursor` too.
- `pigeonholed watch --project <id>` prints new events as JSON lines, so an agent that can run
  commands is woken by a message instead of repeating `wait_for_messages`.

### Changed

- The first update check runs right at start, and a failed check is repeated after 5 minutes.
- Messages brought in by `fetch_history` are no longer delivered to monitors one by one. Monitors get
  `history_filled`; read the messages with `get_history`.

### Fixed

- Adding a contact accepts numbers pasted with invisible characters or unusual spaces, with or without
  `+`. They used to be refused although they looked right.
- A number typed without its country code (`0555…` or `555…`) is refused with a hint instead of being
  looked up as another country's number. Numbers of 10 digits or fewer need the `+`.
- Windows: installing an update from inside the app stopped after the download.
- The monitor `cursor` never moves back: after an edit of an old message, a resumed monitor no longer
  delivers the messages after it a second time.
- The `cursor` is never empty, also before the first event.
- Old messages from `fetch_history` are not replayed as new and no longer push new messages out of a
  replay.
- History syncs are delivered oldest first.
- A waiting agent whose project was taken away is always told so; at times it was told that the monitor
  had expired and to open it again.
- macOS: with *Open at login* on, the system notice and Login Items & Extensions show Pigeonhole with
  its icon instead of the developer's name. An entry made by 0.0.1 is replaced at the first start.
- macOS: after running for a while, a click on the menu-bar icon could open a panel that was never
  drawn. The app now notices this, shows the panel again and logs where it was.

## [0.0.1] - 2026-12-23

First public release.

### Highlights

- Connect AI agents to your WhatsApp, limited to the contacts and groups you allow per project.
- Voice and video messages transcribed on your own machine.
- Privacy masking of IBANs, ID and card numbers, and keyword alerts.
- Quiet hours, time-limited agent access and a daily activity report.
- One-click connect for Claude, Codex, Cursor and OpenCode.
- Runs on macOS (Apple Silicon and Intel) and Windows 10/11.

### Added

- macOS menu-bar app (Tauri 2) with a Go sidecar (`pigeonholed`) built on whatsmeow.
- The main window shows in the Dock and in Cmd-Tab while it is open; closed, the app stays in the menu bar.
- In-app updates: a check at start and every 6 hours, an Updates page in the sidebar with the installed
  version, the new version and its notes, and a note in the menu-bar panel. An update installs only
  when the owner approves it; its signature is checked, and the app restarts on the new version.
- Pair a personal WhatsApp account as a linked device by QR code, with a risk notice to accept.
- Projects: group allowed contacts (added by phone number, checked against WhatsApp) and groups
  (picked from the account).
- Fail-closed permission gate for every incoming event and outgoing action, with phone number to
  LID resolution. Unknown LIDs are held in memory for up to 10 minutes and dropped if they do not
  resolve to an allowed member.
- Agents with their own tokens (stored as hashes), project scope and read or read+write
  permission. Tokens can be revoked.
- MCP server over Streamable HTTP on `127.0.0.1` and a `pigeonholed mcp-stdio` bridge for stdio-only
  clients.
- MCP tools: `hello` (required first call), `list_projects`, `open_monitor`,
  `wait_for_messages`, `close_monitor`, `get_history`, `fetch_history`, `get_media`, `send_message`,
  `send_reaction`, `send_media`, `mark_read`. Every tool that targets a chat takes `chat`, the
  same value `list_projects` returns; send and message actions report the `chat` and `message_id`
  they acted on.
- `open_monitor` can replay stored messages after a message id or time (`since`) and hide the
  account's own messages (`include_own: false`); `wait_for_messages` returns a resume `cursor`.
- Mandatory rate limits (defaults: 6/min and 60/h per agent, 20/h per chat, 200/24 h per
  account), 1–3 s random delay with typing indicator, and a persisted kill switch.
- Append-only audit log of every MCP call, send, monitor, project, member, agent and connection
  event.
- Retention: messages and media 30 days, audit log 90 days (adjustable).
- Local control API with a per-launch token and `Host`/`Origin` checks.
- Signed and notarized DMGs for Apple Silicon and Intel, and signed in-app updates, built by GitHub Actions.
- Extension system for features that need tools or models on the Mac, off by default, turned on
  from the new Extensions page. With every extension off, tools and events are unchanged.
- Voice and video transcription extension: local transcription with whisper.cpp and ffmpeg
  (detected, or chosen by file; nothing is installed automatically), pinned and hash-checked
  model downloads, per-project selection, video segments with a language per segment, optional
  keyframes, and a self-test with a spoken sample.
- MCP: `get_transcript` and `transcribe` tools, a `keyframe` option on `get_media`, and
  `processing`, `transcript` and `transcript_failed` monitor events.
- Sensitive data masking (Settings → Privacy): masks IBANs, Turkish national ID numbers and card
  numbers (checksums required), and optionally phone numbers and e-mail addresses, in what agents
  read (monitor events, history, transcripts). Digits of any script and numbers split by spaces,
  dots, dashes or slashes are recognised. Stored data is never changed; audit rows record only how
  many values were masked.
- Keyword alerts (Settings → Alerts): owner-defined words or phrases, case- and
  diacritic-insensitive (Turkish-aware), whole word or anywhere, optionally per project. Matching
  events carry `alert.keywords`; `open_monitor` takes `alerts_only`; an optional notification shows
  the chat name and keyword only; matches are audited by keyword id.
- `get_history` takes `since` or `days` (1–30). New `fetch_history` tool asks the linked phone for
  older messages of an allowed chat (on-demand history sync), with `history_filled` and
  `history_fill_failed` monitor events. Max 3 per hour per agent.
- Activity marks transcript rows with a badge; the menu-bar panel shows how many messages are
  being transcribed.
- Activity report (Report page and a tray popover line): today, yesterday, the last 7 days or a
  custom range, with summary counts, an hourly or daily chart, per-agent and per-chat rows that
  open the Activity log filtered, CSV copy and an optional end-of-day summary notification. Built
  from the activity log only (counts, never content); the log gets an index on time.
- Time-limited agent access: when approving a connection or creating a token, choose 1 hour,
  8 hours, until the end of today, 7 days, a date and time, or no limit. The Agents page shows
  the time left and can extend, shorten or remove the limit. Expired agents are refused at once,
  then revoked (tokens deleted, monitors closed, audited), also at startup.
- Quiet hours (Settings → Quiet hours): a weekly schedule (local time, ranges may cross
  midnight) of when agents may send, or may not. Closed sends are refused with the reopening time
  or, as an option, queued and sent when sending opens (re-checked then, kept across restarts,
  expire after 72 hours, cancellable, audited without content). `hello` reports the state; the
  tray popover shows "Quiet hours until …".
- Design pass: a Pigeonhole theme from the logo colors (light and dark, contrast checked), one
  Lucide icon and color per activity type and status, sparklines, an activity mix bar and
  send-limit usage bars, and Export on the Activity log and Report (CSV with a UTF-8 BOM, or
  JSON, saved to a file you pick; counts and metadata only, never message content).
- Windows 10/11 (x64) support: a system-tray app with the panel placed next to the tray icon on
  any taskbar edge and an icon that follows the light or dark taskbar, a per-user NSIS installer
  with signed in-app updates (`windows-x86_64` in `latest.json`), data under
  `%LOCALAPPDATA%\Pigeonhole`, tokens in Windows Credential Manager, the peer process of a
  connection named from the TCP table and its Authenticode signature (`verified_publisher`,
  `os_system`), transcription with `whisper-cli.exe` and winget's ffmpeg in a Job Object, and UI
  text that names Windows things on Windows. The installer is not code-signed, so SmartScreen may
  warn on first run.
- Edit an agent's projects after approval (Agents page, `PUT /api/agents/{id}/projects`): the
  agent sees the new set on its next call, its monitors on removed projects close at once, and the
  change is audited (`agent.projects`, project ids only).
- Sidebar redesign: grouped navigation (Overview, Access, Setup), a sky pill for the current page,
  count badges, and a status card with the WhatsApp link and a kill-switch shortcut.
- Dialogs keep their title and actions in view and scroll their body in a short window.
- `POST /api/shutdown` on the control API, used by the shell to stop the sidecar gracefully.
- System notifications are opt-in: Settings → Notifications → Show system notifications (off by
  default, setting `system_notifications`) asks macOS for permission and shows whether
  notifications are allowed; connection requests, keyword alerts and the end-of-day summary
  notify only while it is on. The menu-bar dot shows only while something needs the owner
  (pending request, kill switch on, WhatsApp not connected).
- The macOS menu-bar panel is a non-activating panel that opens over full-screen apps on the
  current space instead of switching to the Desktop.
- Quiet-hours and kill-switch refusals tell agents not to retry ("Sending is paused by quiet
  hours until 09:00 (Europe/Istanbul) … Do not retry before then.").
- Released under the GNU General Public License v3.0 only (GPL-3.0-only).

[0.0.2]: https://github.com/furkanmeclis/pigeonhole/releases/tag/v0.0.2
[0.0.1]: https://github.com/furkanmeclis/pigeonhole/releases/tag/v0.0.1
