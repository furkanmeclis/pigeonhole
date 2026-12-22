# Task 18: Connect agents by approval (OAuth), not by copying tokens

Owner decision (22.12.2026): no send-approval mode. Replace manual token handling with an
OAuth-style flow: the owner copies a ready prompt into the agent's chat, the agent connects, an
approval request appears in BOTH the tray popover and the main window (and a macOS notification),
the owner approves, and the agent is connected. No token is ever shown, typed or pasted.

## Flow
1. Agents page / onboarding: "Connect an agent" → pick the client (Claude Code, Codex, OpenCode,
   Claude Desktop, Other) → Pigeonhole shows a short prompt to copy, e.g. for Claude Code:
   "Connect to my Pigeonhole WhatsApp gateway: run `claude mcp add --transport http pigeonhole
   http://127.0.0.1:<port>/mcp`, then authenticate it with /mcp and wait while I approve it in
   Pigeonhole." (one localized template per client; exact commands verified against each client's
   current docs — verify, don't guess.)
2. The agent runs it. The client hits /mcp without a token → standard MCP authorization (OAuth 2.1:
   401 + `WWW-Authenticate` with resource metadata (RFC 9728), authorization-server metadata
   (RFC 8414), dynamic client registration (RFC 7591), authorization code + PKCE S256, loopback
   redirect URIs only).
3. The authorize endpoint (served by the sidecar on 127.0.0.1) opens in the browser and shows a
   plain page: "Approve this connection in Pigeonhole (menu bar)" with a short code (e.g. 4 words
   or 6 chars) that the panel also shows, so the owner can match them. The page polls and redirects
   back to the client when approved, or shows "Denied" / "Expired".
4. Pigeonhole shows the pending request at the same time in: the tray popover (top card), the main
   window (banner on every page + Agents page list), and a macOS notification ("Claude Code wants
   to connect", clicking opens the panel). The tray icon gets a badge/attention state while a
   request is pending.
5. Approve dialog (popover and main window): client name (from registration, untrusted, rendered
   as text), the matching code, an editable agent name, projects (multi-select, none preselected),
   read or read+write. Deny is one click. Requests expire after 10 minutes.
6. On approve: an agent row is created/linked; the client gets an access token (short-lived, e.g.
   1 h) and a refresh token (long-lived, rotating, stored only hashed). Revoking the agent in the
   Agents page invalidates both immediately. Every step is audited (requested, approved by owner,
   denied, expired, token refreshed, revoked).

## Clients without OAuth / stdio
- Claude Desktop (stdio via `pigeonholed mcp-stdio`): the bridge starts without a token, asks the
  sidecar for approval through the same pending-request flow (device-code style), and once
  approved stores its refresh token in the login Keychain written by `pigeonholed` itself (same
  executable reads it later, so no prompt), service `app.pigeonhole.desktop.agent`, account =
  agent id. The user never sees it.
- Keep "Advanced: create a token manually" for clients that support neither (token shown once, as
  today), collapsed by default.

## Security requirements
- Fail closed: a pending/unapproved client gets nothing beyond 401. Approval only from the
  Pigeonhole UI (control API with control token), never from the browser page or the MCP side.
- PKCE S256 mandatory; redirect URIs must be loopback (127.0.0.1/localhost/[::1]) and exactly
  match the registered ones; state/code single-use; codes expire in 60 s after approval.
- Host/Origin checks as today on all new endpoints; the authorize page has a strict CSP and no
  external resources.
- Rate-limit registrations and pending requests (e.g. max 5 pending; extra → 429) so a local
  process can't spam the owner.
- The client-supplied name is untrusted text: escaped everywhere, length-limited, and the dialog
  says "reported by the client".
- Tokens/refresh tokens stored hashed (SHA-256) like agent tokens today; access token carries the
  agent id; existing `hello` requirement and scopes unchanged.

## Tests
- Sidecar: full OAuth round trip in-process (metadata → register → authorize → approve via control
  API → token → MCP call), PKCE failure, wrong redirect, replayed code, expired request, deny,
  revoke kills access + refresh, refresh rotation, pending cap, Host/Origin.
- UI: pending request appears in popover and main window from SSE; approve/deny calls; i18n parity.
- Manual (owner): Claude Code end-to-end on the real account after the build.
