# First field test (22.12.2026)

The maintainer paired a real WhatsApp account and drove Pigeonhole from Claude Code over HTTP MCP
(bearer token) in a one-person project.

## Results

| Tool | Result |
|---|---|
| `hello` | OK: projects, write permission and limits in one reply |
| `list_projects` | OK |
| `send_message` | OK, delivered and answered |
| `send_message` + `reply_to` | OK, quoted reply shows correctly on the phone |
| `send_reaction` | OK, reaction shows correctly on the phone |
| `open_monitor` / `wait_for_messages` | OK, reply arrived within seconds |
| `close_monitor` | OK |
| `get_history`, `get_media`, `send_media`, `mark_read` | Not tried |

Linked device shows as "Pigeonhole" (desktop).

## Findings and what was done

1. Inconsistent parameter names (`jid` vs `chat`) — Task 17: `chat` everywhere, example call in
   every tool description.
2. Events can be lost between monitors — Task 17: `open_monitor` `since` replay with `cursor`.
3. Own messages come back as events — Task 17: `include_own` option (default true).
4. Token exposed on the command line during setup — Task 18: OAuth-style owner approval instead
   of copying tokens (Keychain-token approach dropped by the maintainer).
5. Results don't say which chat they went to — Task 17: results carry `chat` and `message_id`.
6. Approval-before-send mode — rejected by the maintainer.

Also from the maintainer: right-click menu should behave natively, and title-bar double-click must
toggle zoom/restore (Task 17).

## Still to test

- `get_history` paging, `get_media` (>5 MB local path), `send_media`
- Rate-limit error and retry info, monitor expiry error
- Group chat `sender` / `sender_name`
- The approval connect flow (Task 18) end to end on the real account
