<p align="center">
  <img src="assets/brand/poster.png" alt="Pigeonhole: many agents, one guarded door" width="100%">
</p>

<p align="center">
  <strong>Many agents, one guarded door.</strong><br>
  Give AI agents access to the WhatsApp chats you choose, and nothing else.<br>
  <a href="https://furkanmeclis.github.io/pigeonhole/">furkanmeclis.github.io/pigeonhole</a>
</p>

<p align="center">
  <a href="https://github.com/furkanmeclis/pigeonhole/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/furkanmeclis/pigeonhole/actions/workflows/ci.yml/badge.svg"></a>
  <a href="https://github.com/furkanmeclis/pigeonhole/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/furkanmeclis/pigeonhole?label=release"></a>
  <a href="LICENSE"><img alt="License: GPL-3.0-only" src="https://img.shields.io/badge/license-GPL--3.0--only-blue"></a>
  <img alt="Platform: macOS 13+ | Windows 10/11" src="https://img.shields.io/badge/platform-macOS%2013%2B%20%7C%20Windows%2010%2F11-lightgrey">
</p>

> [!NOTE]
> Download the latest version from [Releases](https://github.com/furkanmeclis/pigeonhole/releases/latest)
> or the [website](https://furkanmeclis.github.io/pigeonhole/): a signed and notarized DMG for
> macOS 13+ and an installer for Windows 10/11. See [Install](#install).

---

Pigeonhole is a menu-bar app for macOS (and a system-tray app for Windows) that links your personal WhatsApp account as a linked device
(by QR code) and exposes **only the contacts and groups you explicitly allow** to AI agents over
the [Model Context Protocol](https://modelcontextprotocol.io). You group allowed chats into
projects, give each agent its own token and scope, and every agent action goes through a
fail-closed permission gate, mandatory rate limits and an append-only audit log. Everything runs
on your computer. There is no Pigeonhole server and no cloud relay.

> [!IMPORTANT]
> Pigeonhole is **not affiliated with, endorsed by or sponsored by WhatsApp or Meta**. It uses an
> unofficial client protocol (via [whatsmeow](https://github.com/tulir/whatsmeow)). Using
> unofficial clients can get a WhatsApp account restricted or banned. You use it at your own
> risk, and you are responsible for having the consent of the people whose conversations you
> share with an agent.

## Why

An AI agent that helps you with a client project needs to read and answer that client's
messages. It does not need your family group, your bank's OTP messages or the rest of your
account. Generic WhatsApp bridges hand an agent everything. Pigeonhole starts from nothing and
lets through only what you allow.

## Features

- **Pair by QR.** Links as a WhatsApp linked device. Your phone stays the primary device.
- **Projects.** Name a project, add contacts (by phone number or username, checked against WhatsApp) and
  groups (picked from your account). A chat can belong to several projects.
- **Per-agent tokens.** Each agent gets its own token, project scope and read or read+write
  permission. Tokens are shown once, stored only as hashes, and can be revoked at any time.
- **Mandatory identification.** Every MCP session must call `hello` first and say which client it
  is and why it connected. That text goes into the audit log.
- **Live monitor.** Agents open a monitor on a project and long-poll for new events: incoming and
  your own outgoing messages, media, reactions, replies, edits and deletions.
- **History and media.** Stored history for allowed chats (also "the last 7 days"), media
  download (images inline, other files by local path), and older messages fetched from your phone
  on request for chats that were added later.
- **Sending, with limits.** Text, replies, reactions and media, only to chats in the agent's
  projects, under rate limits that cannot be turned off.
- **Kill switch.** One click in the menu bar stops all sending.
- **Quiet menu bar.** The menu-bar icon shows a dot only while something needs you: an agent
  waiting for approval, the kill switch on, or WhatsApp not connected (QR scan, logged out,
  disconnected). System notifications (connection requests, keyword alerts, the end-of-day
  summary) are off until you turn on Settings → Notifications → Show system notifications. The
  menu-bar panel also opens over full-screen apps, on the current space.
- **Append-only audit log.** Every MCP call (allowed or denied), send, monitor change, project,
  member or agent change and connection event. It cannot be edited or deleted from the UI.
- **Local-only.** The MCP server and the control API listen on `127.0.0.1` only.
- **Privacy and alerts.** Masking of sensitive data in what agents read, and keyword alerts for
  messages you want to know about. Both are off until you turn them on in Settings. See
  [Privacy and alerts](#privacy-and-alerts).
- **Time-limited access.** Give an agent access for 1 hour, 8 hours, until the end of the day,
  7 days or until a date you pick; it is disconnected and revoked when the time is up. See
  [Time-limited agent access](#time-limited-agent-access).
- **Activity report.** Today, yesterday, the last 7 days or any range: what agents read and
  sent, alerts, refusals, by hour or day, per agent and per chat. Counts only. See
  [Activity report](#activity-report).
- **Quiet hours.** A weekly schedule of when agents may send, with an optional queue that
  sends held messages when sending opens. Off by default. See [Quiet hours](#quiet-hours).
- **Extensions (optional).** Voice and video transcription on your Mac, with tools you install.
  Off until you turn it on. See [Extensions](#extensions).

## Screenshots

All screenshots use made-up demo data (`sidecar/cmd/pigeonhole-demo-seed`); no real account or
contact is shown.

| Projects | Activity (dark) |
| --- | --- |
| ![Projects](screenshots/light-projects.png) | ![Activity log, dark theme](screenshots/dark-audit.png) |
| **Connecting an agent** | **Setup** |
| ![Agent token dialog](screenshots/light-agents-token.png) | ![Onboarding QR step](screenshots/light-onboarding-qr.png) |
| **Menu-bar panel** | **Menu-bar panel (dark)** |
| ![Menu-bar panel](screenshots/popover-light.png) | ![Menu-bar panel, dark theme](screenshots/popover-dark.png) |

More in [`screenshots/`](screenshots/).

## How it works

```mermaid
flowchart LR
    subgraph Agents
        A1[Claude Code]
        A2[Claude Desktop]
        A3[Other MCP clients]
    end
    subgraph Mac["Your Mac"]
        subgraph App["Pigeonhole.app"]
            UI["Window + menu-bar tray (Tauri)"]
            subgraph Sidecar["pigeonholed (Go sidecar)"]
                MCP["MCP server<br/>127.0.0.1:47821/mcp"]
                CTRL["Control API<br/>127.0.0.1, per-launch token"]
                GATE{"Permission gate<br/>+ rate limits<br/>+ audit log"}
                WA["whatsmeow client"]
                DB[("SQLite<br/>app.db + wa.db")]
            end
        end
    end
    WAN(("WhatsApp"))

    A1 -- "Bearer agent token" --> MCP
    A2 -- "stdio bridge" --> MCP
    A3 -- "Streamable HTTP" --> MCP
    UI --> CTRL
    MCP --> GATE
    CTRL --> GATE
    GATE <--> WA
    GATE <--> DB
    WA <--> WAN
```

- All business logic lives in the Go sidecar (`pigeonholed`). The Tauri shell only draws the UI and
  the tray, supervises the sidecar and keeps the control token in the macOS Keychain (Windows
  Credential Manager on Windows).
- Every incoming WhatsApp event passes the gate first. If its chat is not in any project, it is
  dropped before it touches disk.
- Every outgoing action passes the gate. If the target chat is not in a project the agent is
  allowed to use, it is refused and the refusal is logged.

## Install

1. Download the disk image for your Mac from
   [Releases](https://github.com/furkanmeclis/pigeonhole/releases/latest):
   `Pigeonhole_<version>_aarch64.dmg` for Apple Silicon (M1 and later) or
   `Pigeonhole_<version>_x64.dmg` for Intel. Not sure? *Apple menu → About This Mac* shows
   "Chip: Apple M…" on Apple Silicon and "Processor: Intel" on Intel.
2. Open the DMG and drag Pigeonhole into Applications. Release builds are signed with a Developer
   ID certificate and notarized by Apple.
3. Start Pigeonhole. It lives in the menu bar. While its window is open it also shows in the Dock
   and in Cmd-Tab; close the window and it goes back to the menu bar only.

Pigeonhole checks for a new version at start and every 6 hours. When one is out, the menu-bar
panel says so and the **Updates** page in the sidebar shows what's new; it installs only when you
approve it, checks the update's signature first and restarts itself.

A release can also be **required**, for example for a security problem. Pigeonhole then stops, tells you
why and disconnects agents until the update is installed. Some updates change the database: the
Updates page says so first, because you cannot go back to the older version afterwards.

**Updating from 0.0.1:** 0.0.2 changed the database, so you cannot go back to 0.0.1 afterwards. On
Windows, 0.0.1 downloads the update but cannot install it: download the latest installer from
[Releases](https://github.com/furkanmeclis/pigeonhole/releases/latest) and run it.

Requires macOS 13 or later, Apple silicon or Intel.

### Windows

1. Download `Pigeonhole_<version>_x64-setup.exe` from
   [Releases](https://github.com/furkanmeclis/pigeonhole/releases/latest).
2. Run it. It installs for your user only (no administrator rights) into
   `%LOCALAPPDATA%\Pigeonhole`.
3. Start Pigeonhole. It lives in the notification area of the taskbar; if the icon is hidden,
   open the overflow (^) and drag it onto the taskbar. Updates use the same signature-checked
   updater as on macOS.

> [!WARNING]
> The Windows installer is **not code-signed** (Pigeonhole has no Windows code-signing
> certificate). Microsoft Defender SmartScreen may say "Windows protected your PC" the first
> time: choose **More info → Run anyway** only if you downloaded it from this repository's
> Releases page. The updater still checks every update against Pigeonhole's update key.

Requires Windows 10 (1809 or later) or Windows 11, x64. WebView2 is installed if missing.
On Windows, data lives in `%LOCALAPPDATA%\Pigeonhole`, and the tokens that macOS keeps in the
Keychain are kept in Windows Credential Manager (*Control Panel → Credential Manager → Windows
Credentials*, entries starting with `Pigeonhole`).

## Quick start

1. **Pair.** Open the window from the menu-bar icon, go to **Connection** and scan the QR code
   with WhatsApp on your phone (*Settings → Linked devices → Link a device*). Read and accept the
   risk notice.
2. **Create a project.** Under **Projects**, create one, for example "Acme website".
3. **Add chats.** Add contacts by phone number in international format (`+905551112233`) or by
   WhatsApp username (`@sample.person`), and/or pick groups from your account.
4. **Create an agent.** Under **Agents**, add an agent, choose its projects and whether it may
   send. Copy the token: it is shown only once.
5. **Connect your client** (below). The agent's first call must be `hello`.

### One-click setup

**Agents → Connect an agent** lists the AI apps Pigeonhole finds for your user account and
adds itself to the one you pick. Nothing is approved in advance and no token is written to any
file: when the app first connects, Pigeonhole asks you to approve it as usual.

| App            | Settings file                                                                 | Entry written as `pigeonhole`                         |
|----------------|-------------------------------------------------------------------------------|-------------------------------------------------------|
| Claude Code    | `~/.claude.json` (user scope `mcpServers`)                                    | HTTP: `{"type": "http", "url": "http://127.0.0.1:<port>/mcp"}` |
| Claude Desktop | `~/Library/Application Support/Claude/claude_desktop_config.json` (Windows: `%APPDATA%\Claude\…`) | stdio bridge: `pigeonholed mcp-stdio --client-name "Claude Desktop"` |
| Codex          | `~/.codex/config.toml` (`$CODEX_HOME`)                                        | `[mcp_servers.pigeonhole]` with `url = "…/mcp"`       |
| Cursor         | `~/.cursor/mcp.json`                                                          | `{"url": "…/mcp"}`                                    |
| OpenCode       | `~/.config/opencode/opencode.json` or `opencode.jsonc`                        | `{"type": "remote", "url": "…/mcp"}` under `mcp` (or `mcp.servers` if the file already uses it) |

HTTP clients sign in with OAuth; Claude Desktop starts the bundled bridge, which keeps its
approval in the Keychain (Windows: Credential Manager). After connecting, restart the app and
sign in where it needs it: `/mcp` → Authenticate in Claude Code, `codex mcp login pigeonhole`,
`opencode mcp auth pigeonhole`, Cursor's MCP settings.

How the files are changed:

- The previous file is copied to `<file>.pigeonhole-backup-<time>` first; the last 3 copies
  are kept.
- The new file is written atomically with the same permissions. Only the `pigeonhole` entry
  changes: other servers, settings, key order, indentation and JSONC comments stay as they are.
- Links (symlinks, reparse points), files owned by another user, files that do not parse and
  edits that would drop a comment are refused without writing anything. Use the manual setup
  below for those.
- If a different server is already called `pigeonhole`, it is not overwritten unless you
  choose **Replace**. **Remove** deletes only Pigeonhole's own entry.
- Each change is in the Activity log (`client.connect`, `client.disconnect`) with the app and
  the file path.

The manual setup (commands and prompts for each client) is under **Set up from the terminal
instead** in the same dialog.

### Claude Code

```sh
claude mcp add --transport http pigeonhole http://127.0.0.1:47821/mcp \
  --header "Authorization: Bearer <token>"
```

### Claude Desktop

Claude Desktop starts MCP servers over stdio. The sidecar binary has a stdio bridge to the local
HTTP endpoint. Add this to `claude_desktop_config.json`:

```json
{
  "mcpServers": {
    "pigeonhole": {
      "command": "/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed",
      "args": ["mcp-stdio"],
      "env": { "PIGEONHOLE_AGENT_TOKEN": "<token>" }
    }
  }
}
```

The bridge binary sits inside the app bundle at `Contents/MacOS/pigeonholed`. On Windows it is
`%LOCALAPPDATA%\Pigeonhole\pigeonholed.exe`; write the full path with doubled backslashes in
the JSON, for example `"C:\\Users\\<you>\\AppData\\Local\\Pigeonhole\\pigeonholed.exe"`. The
app's **Connect** page shows the ready-made snippet. Pigeonhole must be running for the bridge
to connect. When Pigeonhole restarts, the bridge reconnects on the next tool call.

Without a token the bridge asks for approval in Pigeonhole. Until you approve, the client already sees
the tools, and every call answers that the connection is waiting, with the code that Pigeonhole shows.

### Codex, OpenCode, Antigravity and other MCP clients

Any client that supports the Streamable HTTP transport with custom headers can connect:

| Setting   | Value                                  |
|-----------|----------------------------------------|
| Transport | Streamable HTTP                        |
| URL       | `http://127.0.0.1:47821/mcp`           |
| Header    | `Authorization: Bearer <token>`        |

Clients that only speak stdio can use the `pigeonholed mcp-stdio` command shown above, with the token
in the `PIGEONHOLE_AGENT_TOKEN` environment variable. Check your client's documentation for where its
MCP server configuration lives.

> [!TIP]
> 47821 is the default MCP port. The **Agents** tab shows the current endpoint and a
> ready-to-copy configuration snippet.

## MCP tools

| Tool                | What it does                                                                    |
|---------------------|---------------------------------------------------------------------------------|
| `hello`             | Introduce the session (required first call). Returns projects, write permission, limits and the quiet hours state (`quiet_hours`: `open`, `until`). |
| `list_projects`     | List the agent's projects and their member chats. Each member has a `chat` value that every other tool accepts as is. |
| `open_monitor`      | Open a monitor on a project and return a `monitor_id`. Optional `since` first replays stored messages: those stored after a message id (such as the last `cursor`) or timestamped after an RFC 3339 time, up to 400; optional `include_own: false` hides messages sent from the linked account; optional `alerts_only: true` delivers only messages that matched a keyword alert (and history events). Also returns a `cursor`. |
| `wait_for_messages` | Long-poll a monitor for new events (default 25 s, max 55 s). Returns a `cursor`: the point to resume from, set even when no event came. |
| `close_monitor`     | Close a monitor. Monitors idle for 10 minutes close on their own; reopen with `since` set to the last `cursor` to miss nothing. |
| `get_history`       | Stored message history of a chat in one of the agent's projects, oldest first. Optional `since` (RFC 3339) or `days` (1–30) limits it to a period; `more: true` then means older messages of the period were left out (page with `before`). `no_older_stored: true` means nothing older of the chat is stored; `hint` is added when `fetch_history` may bring more. |
| `fetch_history`     | Ask the linked phone for older messages of an allowed chat, `days` back (1–30, default 7). Returns `status: requested` at once; monitors get `history_filled` (`history.count`) or `history_fill_failed` (`history.reason`) within about a minute. Max 3 per hour per agent, one request per chat at a time. |
| `get_media`         | Download a message's media. Images up to 5 MB inline, otherwise a local path. With `keyframe` (1-based), returns a still of a transcribed video instead. |
| `get_transcript`    | Read the stored transcript of a voice, audio or video message (transcription extension). |
| `transcribe`        | Queue transcription of an older voice, audio or video message; the result arrives on the monitor. Max 10 per hour per agent. |
| `send_message`      | Send text, optionally as a reply. Returns the `chat` and the new `message_id`. Rate limited. |
| `send_reaction`     | React to a message with an emoji (empty emoji removes it). Optional `chat` must match the message's chat. Rate limited. |
| `send_media`        | Send an image, video, audio or document from base64 data or the outbox folder. Returns the `chat` and the new `message_id`. Rate limited. |
| `mark_read`         | Send a read receipt. Only when explicitly called. Optional `chat` must match the message's chat. |

A chat can be written as `+905321234567`, `905321234567`, `…@s.whatsapp.net`, `…@g.us` or `…@lid`.
Replay with `since` covers new messages and reactions only. Edits and deletions of messages from
before `since` are not replayed; a replayed message shows its current text. An edit or deletion id
used as `since` resolves to the edited message's own row. After a message id, older messages that
`fetch_history` brought in are left out as well; a time includes them. If more than 400 messages qualify, the
newest 400 are replayed and `truncated` is set: fetch the rest with `get_history`.

Treat `cursor` as opaque and keep the latest one. It never moves back, so an edit of an old
message does not make a resumed monitor repeat what came after it.

### Following a project from the command line

An agent that can run commands does not have to repeat `wait_for_messages`. `pigeonholed watch`
waits for it and prints one JSON line per event, and nothing while the chat is quiet:

```sh
/Applications/Pigeonhole.app/Contents/MacOS/pigeonholed watch --project <project id>
```

- Each line is the event as `wait_for_messages` returns it, plus `cursor`. To continue after
  stopping, pass the last line's cursor as `--since`. A line with `type: events_missing` means that
  some events were left out: read them with `get_history`.
- `--alerts-only` and `--include-own=false` work as in `open_monitor`.
- It asks for approval in Pigeonhole the first time, as an agent of its own ("Pigeonhole watch", or
  the name in `--client-name`), or uses the token in `PIGEONHOLE_AGENT_TOKEN`. Scope, masking and the
  audit log are the same as for every agent.
- It resumes by itself when the monitor was closed or Pigeonhole restarted. It stops with an error
  when the owner pauses access, takes the project away or revokes the agent.

### Reading a period, and older messages

`get_history` with `days: 7` returns what Pigeonhole stored for the chat in the last week. If the
chat was added to a project later, older messages were never stored: `fetch_history` asks your
phone for them (WhatsApp's on-demand history sync, up to 6 requests of 50 messages, anchored on
the oldest stored message). The answer takes the same path as every other message: only chats in
an active project are stored. Monitors get one `history_filled` event, not the messages
themselves; call `get_history` again to read them.

- The phone must be online and decides how much it sends. If it does not answer within 60
  seconds, monitors get `history_fill_failed` with `reason: no_response`; `not_connected` and
  `send_failed` are reported the same way.
- With no stored message to anchor on, the request names only the chat and the current time;
  WhatsApp may answer with nothing in that case.
- This was tested with fakes; it depends on the phone's behaviour, which cannot be tested here.
- The kill switch's "also block reading" option blocks `fetch_history` like every read tool, and
  masking applies to what `get_history` returns.

## Privacy and alerts

Core settings, off by default. Turned on in the app's **Settings** page.

### Sensitive data masking

Settings → Privacy. 
Masks sensitive values in what agents read: message text, media captions, quoted text and
transcripts in `wait_for_messages`, `get_history` and `get_transcript`. WhatsApp and Pigeonhole
keep the original; only the agent's copy is masked. Message ids, chat values and JIDs,
timestamps and display names are never masked. Note that the chat value of a phone contact
(`905321234567@s.whatsapp.net`) contains the phone number, and names are shown as WhatsApp
reports them.

- **Matching.** Digits of any script (Arabic-Indic, full-width, …) count, and numbers split by
  spaces, dots, dashes, slashes or brackets are joined before checking; letters right next to a
  number do not hide it. A run of digits that contains a valid value is masked as a whole.
- **Categories.** On by default: IBANs (any country, checked with the ISO 13616 mod-97 checksum)
  as `[IBAN]`, Turkish national ID numbers (with their checksum) as `[TCKN]` and card numbers
  (13–19 digits passing the Luhn check) as `[CARD]`. Off by default: phone numbers (`+…`,
  `90 5xx…`, `05xx…` and `5xx…`) as `[PHONE]` and e-mail addresses as `[EMAIL]`. Values are replaced whole.
- **Scope.** All projects or selected ones. A chat is masked for an agent if any of the agent's
  projects that contain the chat has masking on, as of the moment the agent reads.
- **For agents.** `hello` lists `masking` under `features` with a short note. The audit log
  records how many values were masked (`redacted=<n>`), never the values.
- If the masking setting cannot be read, everything is masked.

### Keyword alerts

Settings → Alerts. Words or phrases you want to know about, such as "urgent" or "refund request".

- **Scope.** Only messages that the permission gate let through and that were stored (chats in an
  active project) are checked, plus transcripts made by the transcription extension. Each keyword
  can be limited to projects.
- **Matching.** Case and diacritics do not matter, Turkish letters included (`İ`, `I` and `ı` all
  match `i`; `ş` matches `s`). By default a keyword matches whole words only; "anywhere" also
  matches inside longer words. Spaces inside a phrase match any run of spaces.
- **For agents.** A matching event carries `alert: {"keywords": [...]}` on monitors of the
  chat's projects; `open_monitor` with `alerts_only: true` delivers only those. `hello` lists
  `keyword_alerts` under `features`. Masking still applies to the delivered text; matching runs on
  the original inside Pigeonhole.
- **Notification.** Optional (on by default once alerts are on, shown only while Settings →
  Notifications → Show system notifications is on): the keyword and the chat's name, never the
  message, at most one per chat per minute. Messages from a history sync are marked but do not
  notify.
- **Audit.** Each live match writes a `keyword.alert` row with the keyword ids only.

## Activity report

The Report page and a line in the tray popover ("Today: 3 agents · 41 read · 6 sent · 1 alert")
summarise what agents did. They are built only from the activity log and stored counts on this
computer: no AI, never message content.

- **Periods:** today, yesterday, the last 7 days, or a custom range of up to 92 days.
- **Summary:** agents active, messages read and sent, reactions, keyword alerts, denied attempts,
  quiet hours refusals and queued sends, transcriptions and masked values.
- **Chart:** by hour for one day, by day for longer periods (read, sent, reactions, alerts or
  denied).
- **Per agent and per chat:** calls, messages read and sent, reactions, alerts and the last
  activity. Each row and card opens the Activity log already filtered.
- **Copy as CSV** puts the counts on the clipboard.
- **End-of-day summary** (off by default): a notification at the time you choose with today's
  counts (shown only while system notifications are on).
- For scripts, `GET /api/report?range=today|yesterday|7d|custom&from=YYYY-MM-DD&to=YYYY-MM-DD`
  on the control API returns the same aggregates.

## Time-limited agent access

When you approve a connection (browser sign-in or the stdio bridge's device code, in the main
window or the tray popover) or create a manual token, choose how long the access lasts: 1 hour,
8 hours, until the end of today, 7 days, until a date and time you pick (at most a year ahead),
or no limit (the default).

- The Agents page shows "Expires in …" or "Expired" for each agent. Change the limit there:
  a new limit from now, one more day, or remove it.
- Once the time is up, every credential of the agent (manual token, OAuth access and refresh
  tokens) is refused, even before cleanup runs. Pigeonhole then revokes the agent: it deletes its
  tokens, closes its monitors, drops its queued sends and writes an `agent.expire` audit row.
  Agents whose limit passed while the app was not running are revoked at startup.
- An expired agent stays revoked; connect it again to give it new access.

## Quiet hours

Settings → Quiet hours. Off by default. A weekly schedule decides when agents may send messages,
reactions, media and read receipts. Reading is never affected.

- **Schedule.** Per weekday, up to 6 ranges (`HH:MM`–`HH:MM`) in the local time zone of the
  computer Pigeonhole runs on. A range that ends before it starts runs past midnight
  (`22:00`–`07:00`; `20:00`–`00:00` ends at midnight). Ranges may not overlap, also across
  midnight and from Sunday into Monday. Presets ("Weekdays 09:00–18:00", "Every day
  08:00–22:00") and "copy this day to all days" fill the week; a summary line says in plain
  words what the schedule means.
- **Meaning.** One switch: "agents may send only inside these hours" (the default) or "agents may
  not send inside these hours".
- **When sending is closed.** `send_message`, `send_reaction`, `send_media` and `mark_read` are
  refused with an error that says when sending reopens and not to retry before then, e.g.
  "Sending is paused by quiet hours until 09:00 (Europe/Istanbul) on Mon 2027-01-04
  (2027-01-04T09:00:00+03:00). Do not retry before then." The kill switch refusal likewise tells
  agents not to retry until the owner turns it off. The permission gate, write permission and the kill switch are checked first, as always.
- **Queue (option, off by default).** Instead of refusing, a send is queued and the tool answers
  `queued: true` with `queue_id` and `sends_at`. When sending opens, queued sends go out oldest
  first, each checked again like a live send: agent still connected and read+write, chat still in
  its projects, kill switch, rate limits (a rate-limited send waits for the next pass). A send
  that fails a check is dropped. Queued sends survive a restart (a send that was being sent when
  the app stopped is never sent twice; it is dropped), expire after 72 hours, are capped at 20
  per agent and 100 in all, and can be cancelled in Settings. Revoking an agent drops its
  queued sends.
- **Audit.** `queue.add`, `queue.sent`, `queue.cancel`, `queue.expire` and `queue.fail` rows
  record who, which chat and which tool, never the content. The content is stored only while a
  send waits and is wiped once it is final.
- **For agents.** `hello` returns `quiet_hours` (`enabled`, `open`, `until`, `mode`, `queue`) and
  lists `quiet_hours` under `features` while it is on.
- **Tray.** The tray popover shows "Quiet hours until 09:00" while sending is closed, with the
  number of queued sends.
- If the setting cannot be read, sending stays closed until the schedule is saved again.

## Extensions

Extensions are optional features that need tools or models on your computer. They are off by default
and are turned on in the app's **Extensions** page. With every extension off, agents see exactly the same tools and
events as without them.

### Voice and video transcription

Turns voice messages, audio and videos from allowed chats into text on your computer, with
[whisper.cpp](https://github.com/ggml-org/whisper.cpp) and ffmpeg. Nothing is uploaded.

- **Setup.** Pigeonhole does not install anything itself. It looks for `whisper-cli` and `ffmpeg`
  (Homebrew paths first) or lets you choose the files. If they are missing it shows the command:

  ```sh
  brew install whisper-cpp ffmpeg
  ```

  On Windows, ffmpeg comes from winget (`winget install Gyan.FFmpeg`) and `whisper-cli.exe` from
  the `whisper-bin-x64.zip` of a [whisper.cpp release](https://github.com/ggml-org/whisper.cpp/releases);
  unzip it and choose `whisper-cli.exe` in the app.

- **Models.** Downloaded from a pinned Hugging Face revision and checked against a fixed SHA-256
  before use: `tiny` (78 MB), `base` (148 MB), `small` (488 MB), `medium` (1.5 GB) and
  `large-v3-turbo` (1.6 GB). The app recommends one for the computer's memory. You can also use your
  own model file.
- **What runs.** Only messages that passed the permission gate are transcribed, only for the
  projects you pick. Live messages are transcribed as they arrive; history synced at pairing is
  not, but an agent can ask for an older message with `transcribe`. Videos get timed segments
  with a language per segment, and optionally keyframes every few seconds.
- **For agents.** A voice or video event carries `processing` while a job runs; the result
  arrives on the monitor as a `transcript` event (or `transcript_failed`). `get_history` shows
  finished transcripts, and `get_transcript` reads one. `transcribe` needs only read access,
  because it sends nothing to WhatsApp.
- **Settings.** Projects, language (automatic or fixed), longest message, parallel jobs, video on
  or off, keyframes. A "Test with a sample" button checks the whole setup.

## Safety model

- **Fail-closed gate.** An event or action is allowed only if its chat is a member of a project
  the agent may use. Anything unknown is denied.
- **LID handling.** WhatsApp may address the same person by phone number or by a hidden LID.
  Pigeonhole resolves LIDs to phone numbers. A message from an LID with no known mapping is held
  in memory for up to 10 minutes while the mapping is requested, and dropped if it does not
  resolve to an allowed member. It is never written to disk before that. A contact added by username
  whose number is hidden is allowed by LID (chat value `…@lid`), and keeps that chat value if the
  number becomes known later.
- **Rate limits (always on; values adjustable, not removable).**

  | Scope       | Default        |
  |-------------|----------------|
  | Per agent   | 6 per minute, 60 per hour |
  | Per chat    | 20 per hour    |
  | Per account | 200 per 24 hours |

  Each send also waits a random 1–3 s and shows a "typing…" indicator first.
- **Kill switch.** Stops every send at once. It is persisted, and if its state cannot be read the
  app treats it as on. Agents can still read unless you turn on "Also block reading" in Settings;
  then every tool except `hello` is refused while the switch is on.
- **Agent identity.** Agents are identified by their token, never by what they claim. Revoking a
  token closes its open monitors immediately.
- **Audit log.** Append-only at the database level. Kept for 90 days by default.
- **Retention.** Messages and media of allowed chats are kept for 30 days by default. When a chat
  is removed from its last project, its stored messages and media are deleted.
- **File access.** `send_media` accepts inline base64 data (up to 16 MB) or a file inside the
  app's `outbox/` folder. Symlinks and `..` are resolved and checked.
- **Local surfaces.** Both servers bind to `127.0.0.1` and reject foreign `Host` headers and
  browser `Origin` headers, which blocks DNS rebinding and calls from web pages. The control API
  also needs a per-launch token that only the app knows.
- **Storage.** Data lives in `~/Library/Application Support/` with `0700` directories and `0600`
  files. Agent tokens are stored only as hashes.

See [SECURITY.md](SECURITY.md) for how to report a vulnerability.

## Works with

Any MCP client that supports Streamable HTTP or stdio, including Claude Code, Claude Desktop,
Codex, OpenCode and Antigravity. These names belong to their respective owners. Pigeonhole is
not affiliated with any of them.

## Build from source

Requirements:

- macOS 13+ with Xcode Command Line Tools
- Go (version from [`sidecar/go.mod`](sidecar/go.mod), currently 1.26.4)
- Rust stable (via [rustup](https://rustup.rs)) with the `aarch64-apple-darwin` and
  `x86_64-apple-darwin` targets
- Node.js 22 or later and [pnpm](https://pnpm.io)

```sh
git clone https://github.com/furkanmeclis/pigeonhole.git
cd pigeonhole

# Build the Go sidecar (arm64 + x86_64 + universal) into app/src-tauri/binaries/
bash scripts/build-sidecar.sh

# Run the app in development mode
cd app
pnpm install
pnpm tauri dev
```

Sidecar tests:

```sh
cd sidecar
go vet ./...
go test -race -count=1 ./...
```

On Windows, see [CONTRIBUTING.md](CONTRIBUTING.md#building-on-windows).

Official releases are built, signed and notarized by GitHub Actions. See
[docs/RELEASING.md](docs/RELEASING.md).

## Contributing

Contributions are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md) and the
[Code of Conduct](CODE_OF_CONDUCT.md) first. All changes reach `main` through pull requests
that pass CI and get maintainer approval.

## License

Copyright © 2026 Furkan Meclis (https://github.com/furkanmeclis).

Pigeonhole is free and open source software, licensed under the
[GNU General Public License, version 3 only](LICENSE) (SPDX: `GPL-3.0-only`).

- You may use, study, modify and share it, for any purpose, including commercial use.
- If you distribute Pigeonhole or a modified version (as source or as an app), you must do so
  under GPL-3.0-only and make the complete corresponding source code, including your changes,
  available to the people who receive it.
- It comes with no warranty. See sections 15 and 16 of the license.

Third-party components keep their own licenses. See [NOTICE](NOTICE).

WhatsApp is a trademark of its respective owner. It is mentioned here only to describe
compatibility.
