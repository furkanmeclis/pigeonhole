# Task 18 report: connect agents by approval (OAuth)

Branch feat/ui (worktree pigeonhole-ui). The base was 1e9bd51. Nothing was pushed.

## Commits (all signed off with -s)

| Commit | Subject |
|---|---|
| 7db7d6c | feat(sidecar): connect agents by owner approval (OAuth 2.1) |
| a626684 | feat(sidecar): stdio bridge connects by approval, Keychain refresh token |
| dd9231d | feat(app): connect agents by approval in the window and the popover |
| 692b0d0 | feat(shell): menu-bar attention and notifications for connect requests |
| 492235a | fix(sidecar): revoke approved agents whose credentials are never claimed |

## Changes by brief section

### Flow, steps 1–3 (sidecar: `internal/oauth`)

The sidecar now runs a small OAuth 2.1 authorization server on the same loopback listener as `/mcp`.

**Endpoints**
- `/.well-known/oauth-protected-resource[/mcp]` (RFC 9728).
- `/.well-known/oauth-authorization-server` (RFC 8414).
- `/oauth/register` (RFC 7591): http loopback redirect URIs only, at most 5 per client, 10 registrations per minute, auth method `none`.
- `/oauth/authorize` and `/oauth/authorize/status`.
- `/oauth/token` with three grants: `authorization_code`, `refresh_token`, and device_code (RFC 8628).
- `/oauth/device`.

**`/mcp` without a valid token** returns 401 with `WWW-Authenticate: Bearer resource_metadata="…/.well-known/oauth-protected-resource/mcp"`. An invalid token also gets `error="invalid_token"`.

**Authorize page**
- Self-contained html/template in en or tr, chosen from Accept-Language.
- Says "Approve this connection in Pigeonhole (menu bar)" and shows a match code in the form `XXX-XXX`, drawn from an alphabet without look-alike characters.
- Polls status every 1.5 s. On approval it redirects with code, state and RFC 9207 `iss`. Otherwise it shows Denied or Expired.
- Headers:
  - Nonce CSP: `default-src 'none'`, `form-action 'none'`, `frame-ancestors 'none'`, `connect-src 'self'`.
  - `X-Frame-Options: DENY`, `nosniff`, `no-referrer`, `no-store`.
- Uses no external resources.

**Error handling**
- An unknown client or an unregistered redirect URI gets an error page, never a redirect.
- Other errors redirect with `error`, `state` and `iss`.
- Reloading the page reuses the open request.

### Flow, step 4 (pending request shown in every place)

**Control API** (control token required)
- `GET /api/connect-requests`
- `POST /api/connect-requests/{id}/approve` with `{name, project_ids, can_write}`
- `POST /api/connect-requests/{id}/deny`
- SSE event `connect_requests` `{"requests":[…]}`, sent on subscribe and on every change.

**UI** (`app/src/connect.ts`, `components/ConnectRequests.tsx`)
- The tray popover shows the requests as its top cards.
- The main window shows a banner on every page except Agents, plus an orange count on the Agents nav item.
- The Agents page has its own "Waiting for your approval" list.
- Onboarding step 3 shows the cards too.

**Rust shell**
- `TrayModel.pending` follows the SSE event.
- While a request is pending, the template icon gets a dot. It is drawn at run time: an opaque disc with a transparent ring, top-right.
- The tooltip adds "Agents waiting for approval: N".
- The menu starts with "<client> wants to connect…", which opens the panel.
- Each new request id posts one macOS notification, title "Claude Code wants to connect", body with the code. Clicking it opens the panel through `on_action` → `popover::show`.

### Flow, step 5 (approve dialog)

- Shows "Name reported by the client" with the name as plain text (React escapes it).
- Shows the matching code, with the hint to approve only if it matches.
- The agent name is editable and suggested from the client name.
- The projects multi-select has none preselected. Approve stays disabled until at least one project is picked.
- Read-only by default, with a switch for read+write.
- Deny is one click, both on the card and in the dialog.
- The dialog closes by itself if the request expires or is answered in the other window.
- Requests expire after 10 min.

### Flow, step 6 (tokens and audit)

**What approval creates**
- An agent with `auth='oauth'|'device'` and `client=<reported name>` (migration 003).
- Its own `agents.token_hash` is a random secret that is never revealed.
- Tokens live in `oauth_tokens`, stored as SHA-256 hashes only:
  - Access tokens `pha_…`, 1 h.
  - Refresh tokens `phr_…`, 90 days, rotating, bound to the client_id.
- Revoking the agent deletes both kinds in the same transaction.
- `refreshAgent` in mcpserver now re-reads the agent by id. An access token that expires during a long `wait_for_messages` is therefore not treated as a revocation (test `TestMCP_OAuthAccessTokenExpiresMidWait`).

**Audit actions:** `oauth.register`, `connect.request`, `connect.approve`, `connect.deny`, `connect.expire`, `oauth.token`, `oauth.refresh`, `agent.revoke`. Labels exist in en and tr.

**Added after the live check (492235a):** approving creates the agent before the client redeems its code. A failed redemption used to leave a live agent with no credentials. Now that agent is revoked, and so is an approval left unclaimed past CodeTTL (60 s, for both kinds). Both cases are audited as `connect.expire`.

### Clients without OAuth / stdio

**Device flow.** `pigeonholed mcp-stdio` without a token uses `internal/stdioauth`:
1. Reuses the refresh token stored in the Keychain.
2. If that refresh token has been revoked, deletes it and falls back to the device flow.
3. The device flow prints "Approve this connection in Pigeonhole (menu bar). Code: XXX-XXX" to stderr and polls.
4. The client's `initialize` waits unread in the stdin pipe.
5. Access tokens refresh 2 minutes before expiry, and every rotation is saved again.

**Other details**
- `--client-name` sets the name shown in the dialog.
- `PIGEONHOLE_AGENT_TOKEN` and `--token` work as before.
- `control.BridgeAuth` takes a token function; `Bridge` wraps it.

**Keychain**
- Service `app.pigeonhole.desktop.agent`, account = agent id.
- Written and read by `pigeonholed` itself.
- ~~Accessibility `AfterFirstUnlockThisDeviceOnly`.~~ Wrong: the attribute has no effect in the login (file) keychain and was removed in fix round 1 (see below).
- `PIGEONHOLE_DEV_NO_KEYCHAIN=1` uses an in-memory store instead.

**Advanced manual tokens.** "Advanced: create a token manually" is collapsed by default on the Agents page and in onboarding. Existing manual tokens keep working; existing agents were not migrated.

### Connect an agent (UI)

`components/ConnectAgent.tsx`: tabs for Claude Code / Codex / OpenCode / Claude Desktop / Other, then a localized prompt to copy (`connect.prompts.*`, en and tr).

| Client | What the owner gets |
|---|---|
| Claude Code | "Connect to my Pigeonhole WhatsApp gateway: run `claude mcp add --transport http --scope user pigeonhole http://127.0.0.1:<port>/mcp`. Then ask me to authenticate it with /mcp, and wait while I approve…" |
| Codex | `codex mcp add pigeonhole --url <url>`, then `codex mcp login pigeonhole` |
| OpenCode | `opencode mcp add pigeonhole --url <url> --global`, then `opencode mcp auth pigeonhole` |
| Other | The URL, with "Streamable HTTP with OAuth sign-in" |
| Claude Desktop | A `claude_desktop_config.json` snippet (below) and a note to restart Claude Desktop |

The Claude Desktop snippet: `{"mcpServers":{"pigeonhole":{"command":"<bridge>","args":["mcp-stdio","--client-name","Claude Desktop"]}}}`.

No snippet contains a token (asserted in `connect.test.ts`).

## Client commands verified (sources)

- **Claude Code**: https://code.claude.com/docs/en/mcp
  - `claude mcp add --transport http <name> <url>`
  - `--scope local|project|user`
  - Authenticate with `/mcp`, or `claude mcp login <name>`.
  - http to localhost/127.0.0.1/::1 is allowed.
- **Codex CLI**: https://developers.openai.com/codex/mcp (redirects to https://learn.chatgpt.com/docs/extend/mcp?surface=cli)
  - `codex mcp add <name> --url <url>`
  - `codex mcp login <name>` (DCR supported)
- **OpenCode**: https://opencode.ai/docs/mcp-servers/
  - `opencode mcp add <name> --url <url>`, with `--global` for all projects.
  - OAuth with DCR is on by default.
  - Sign in with `opencode mcp auth <name>`, or `/mcps`.
- **Claude Desktop**: https://claude.com/docs/connectors/custom and https://modelcontextprotocol.io/docs/develop/connect-local-servers
  - Custom connectors connect from Anthropic's cloud and cannot reach 127.0.0.1.
  - It must use a local stdio server in `~/Library/Application Support/Claude/claude_desktop_config.json`, and then be restarted.
  - That is why Claude Desktop uses the device flow.

## cgo or purego: cgo

`internal/keychain/keychain_darwin.go` (build tag `darwin && cgo`) calls Security.framework through `SecItemAdd`, `SecItemCopyMatching` and `SecItemDelete`. The C side is type-checked, and the CF constants (`kSecClass`, …) are used directly.

purego (v0.10.1 was in the module cache) was rejected. It would need `Dlsym` on CF constant symbols and unsafe pointer dereferencing that `go vet` flags, and it gives no type checking for the CF dictionaries.

**Cost:** the sidecar now builds with `CGO_ENABLED=1`.
- Xcode's clang builds both architectures on one Mac (`CC="clang -arch arm64|x86_64"`, `MACOSX_DEPLOYMENT_TARGET=13.0`, matching tauri.conf.json).
- Verified locally: both arches link `Security.framework` (`otool -L`).

**Build and CI changes**
- `scripts/build-sidecar.sh` now fails if the universal binary does not link Security.framework.
- `ci.yml`:
  - The sidecar job sets `CGO_ENABLED=1` and `PIGEONHOLE_SKIP_KEYCHAIN_TEST=1` (the runner's login keychain is not interactive).
  - It adds a darwin/amd64 cgo build step.
  - The app job's sidecar build gets the same env.
- `release.yml`: same env on its build step.
- actionlint passes.

**Non-darwin and no-cgo builds** get `keychain.System()` → `ErrUnsupported`.

**Tests**
- Tests use `keychain.Memory` (the fake).
- The darwin integration test `TestSystem_RoundTrip` writes and deletes only `app.pigeonhole.test.<random>`. It ran and passed locally.

## Security requirements: where each is enforced

- **Fail closed.** A pending client gets only 401. Approve and deny exist only on the control API behind the control token; neither the page nor `/mcp` can approve.
- **PKCE.** S256 is mandatory, the challenge must be 43–128 chars, and the comparison is constant-time.
- **Redirects.** Loopback only, matched exactly against the registered URIs.
- **Codes.** Single-use: consumed on the first attempt, right or wrong. They expire 60 s after approval.
- **Origin and Host.**
  - A `sameOrigin` wrapper on all new MCP-side endpoints requires Origin to be absent or equal to `http://<Host>`.
  - The existing GuardHost check covers Host.
  - The new control endpoints sit behind the existing control guard.
- **Spam limits.** 10 registrations per minute and at most 5 pending requests; more gets 429.
- **Client name.**
  - The sidecar strips control and bidi characters, collapses whitespace and clips the name to 64 runes.
  - The UI renders it as text only.
  - The Rust shell strips control characters again and clips to 40 before native UI.
- **Storage.** Only SHA-256 hashes are stored. Plain token values are absent from the DB file (store test).
- **Unchanged.** `hello` and scopes.

## Test evidence

- **Sidecar.** `go vet ./...` and `go test -race -count=1 ./...` pass in all packages.
  - The required tests are present: TestApp_OAuthRoundTrip (the go-sdk `auth.AuthorizationCodeHandler` with DCR against the real `Run()`), TestAuthorizationCode_RoundTrip, TestPKCE_Failure, TestAuthorize_RequiresPKCE, TestWrongRedirect, TestExpiry, TestDeny, TestPendingCap, TestRegistrationRateLimit, TestOriginCheck, TestClientNameUntrusted, TestDeviceFlow, TestUnclaimedApprovalRevokesAgent.
  - The replayed code, refresh rotation and revoke-kills-access-and-refresh cases are covered in store and oauth tests.
  - Control API: TestAPI_ConnectRequestsApprove, TestAPI_ConnectRequestsDenyAndControlTokenRequired, TestAPI_ConnectRequestsSSE.
  - stdioauth: device flow then Keychain, refresh near expiry, denied, revoked refresh falls back to the device flow.
  - keychain: darwin round trip.
- **App.** `tsc --noEmit`, `vitest run` (45 tests in 9 files) and `pnpm build` all pass.
  - `connect.test.ts`: SSE-driven pending list (load, connect_requests, reconnect refetch, malformed events ignored), approve/deny calls, client commands without tokens, the Claude Desktop bridge config, name suggestion.
  - i18n parity covers the new keys and the dynamic families (`connect.prompts.*`, `agents.auth.*`, the new audit actions).
- **Rust.**
  - `cargo fmt --check` and `cargo clippy --all-targets -- -D warnings` are clean, using `CARGO_TARGET_DIR=…/target-t18`.
  - `cargo test`: 28 tests pass, including the new `apply_connect_requests`, `pending_requests_attention_tooltip_and_notifications`, `client_names_are_cleaned_for_native_ui` and `badge_draws_dot_and_clear_ring`.

## Live results (demo home)

**Setup**
- lsof showed 47821/47822 free.
- Demo home seeded with `pigeonhole-demo-seed` into a scratchpad temp dir.
- `PIGEONHOLE_DEV_NO_KEYCHAIN=1` and a generated control token.
- The only process stopped was my own sidecar, by pid.

**curl round trip** (`scratchpad/oauth-live.sh`)

1. 401 with resource_metadata, then both metadata documents.
2. Register, then the authorize page with CSP and code `PVB-S7X`.
3. Wrong PKCE method → 302 `error=invalid_request` with `iss`.
4. The request is listed by the control API. The `<b>` in the client name comes back as JSON-escaped text.
5. Approve without the control token → 401. Approve with it → `auth=oauth`.
6. The status endpoint redirects with code, state and iss.
7. Wrong verifier → `invalid_grant`.
8. Real exchange → access, refresh, agent_id, 3600 s. A replayed code → `invalid_grant`.
9. MCP initialize, hello and list_projects work with the access token.
10. Refresh rotation works; the old refresh token is then rejected.
11. Revoke → MCP 401, and the new refresh token is rejected.
12. A bad Origin or bad Host → 403. A non-loopback redirect is refused.
13. The audit log has every action.

This run found the orphan-agent issue, fixed in 492235a and re-run green.

**Device flow** (`scratchpad/device-live.py`)
- `mcp-stdio --client-name "Claude Desktop"` with the initialize already in the pipe.
- The request showed as kind `device`, and stderr showed the same code (`FRX-J3Y`).
- Approve via the control API, then initialize, hello and list_projects all worked, and the process exited 0.

## Skipped or open

- **Not done here:**
  - Manual Claude Code end-to-end on the real account (the brief's owner step).
  - Seeing the tray dot and the notification on screen.
  - The notification click. It goes through tauri-plugin-notification 2.8.1 `on_action` ("tap"). In debug builds the plugin posts as com.apple.Terminal, so the click path is only meaningful in a bundled build.
- **RunEvent::Reopen** is not handled; it was not required.
- **Approval waiting in the stdio bridge:** `mcp-stdio` blocks before reading stdin. If Claude Desktop's initialize timeout is shorter than the time the owner takes to approve, the first start fails. The next start succeeds once approved, but the pending device code is not persisted, so a restart asks again.
- **Old manual-token form:** the agent-name and write fields stay inside the collapsed "Advanced" section in onboarding. "Finish" skips agent creation unless that section is open.
- **TR translations** are my own and should get an owner read.

## Fix round 1

Commits on feat/ui, all signed off: b3e173d, ab8c368, 4f83876, 11ef480, 9fbe567, 623bebc.

### Important

1. **Concurrent refresh race (ab8c368).** Refresh is single-flight: a `refreshMu` mutex plus a validity re-check inside it.
   - A failed refresh deletes the Keychain item only if it still holds the token that failed (`dropIfStored`).
   - Test `TestConcurrentRefreshIsSingleFlight`: 16 concurrent `Token()` calls after expiry make exactly 1 refresh request, and the Keychain holds the new token.
   - Test `TestFailedRefreshKeepsNewerStoredToken` covers the conditional delete.
2. **Per-client Keychain items (ab8c368).**
   - account = `client:` + lowercased `--client-name` with whitespace collapsed.
   - The secret is JSON `{agent_id, refresh_token}`.
   - The Store interface is `Get/Set/Delete(service, account)`.
   - Tests: `TestTwoClientsSeparateTokens` and `TestMemory_PerAccount`. The real-Keychain test uses a random throwaway service and two accounts.
3. **Device requests.**
   - (a) Kind is shown on the cards and in the dialog, in the popover and the main window (11ef480).
     - Device hint, verbatim: "Local app via the stdio bridge. There is no code to compare: approve only if you just started it."
     - Device requests show no matching code. OAuth requests keep the code and its hint. en/tr both added.
   - (b) New package `internal/peerproc` (4f83876, 623bebc):
     - It maps the loopback peer port to a PID with `proc_listallpids`, `PROC_PIDLISTFDS` and `proc_pidfdinfo(PROC_PIDFDSOCKETINFO)` via cgo.
     - It reads `proc_pidpath` and the outermost `.app` bundle.
     - It gets the signer from `SecCodeCopyGuestWithAttributes`, `SecCodeCheckValidity` and `SecCodeCopySigningInformation`: leaf certificate summary, team id, identifier and validity.
     - `Signed` means a valid signature with a certificate chain. That includes Apple platform binaries and excludes ad-hoc code.
     - Device requests store their own peer. OAuth requests store the `/register` peer (bounded map, 256 entries).
     - The View exposes `process`, or null. The UI shows "Process: <app or path> (signed by …)", "unsigned", or "Unknown process".
     - This is display only and never used for authorization.
     - No lsof fallback: proc_pidfdinfo works without privileges for the user's own processes. Processes of other users stay unknown.
   - (c) Device request creation is limited to 10 per minute (shared sliding-window helper with registration). Over the limit it returns 429 `slow_down` and audits `connect.request denied`.
4. **Refresh-token reuse (b3e173d).**
   - Migration 004 adds `oauth_tokens.family_id` and the tombstone table `oauth_used_refresh(hash, agent_id, family_id, expires_at)`. Tombstones are kept until the original expiry, and expired ones are pruned on issue.
   - Reuse revokes the family's access and refresh tokens. It audits `oauth.refresh` with result `reuse` (UI label "Token reuse: connection cut off", shown as an error) and responds `invalid_grant`.
   - Tests: `TestRefreshReuse` (store) and `TestRefreshReuseRevokesFamily` (http). Legitimate rotation is still covered.

### Minor

- **M1.** Set uses `SecItemUpdate` with `SecItemAdd` as the fallback. `kSecAttrAccessible` was removed: it had no effect on login (file) keychain items.
  - The data-protection keychain was not used because it needs a `keychain-access-groups` entitlement, which the sidecar binary does not have.
  - The earlier report line claiming `AfterFirstUnlockThisDeviceOnly` was wrong and is now marked as such.
- **M2.** `notification:default` was removed from `capabilities/default.json`. Rust posts the notifications and handles their clicks.
- **M3.**
  - Rust posts at most 1 notification per client name (case-insensitive) every 30 s; test `notifications_rate_limited_per_client`. The panel, window and icon dot still show every request.
  - Device polling faster than half the interval returns `slow_down` (RFC 8628 §3.5). Half rather than the full interval tolerates timer jitter.
- **M4.** The authorize page sets cookie `ph_authz_<request id>` with a 256-bit per-request secret: HttpOnly, SameSite=Strict, Path=/oauth, MaxAge = pending TTL + 2 min.
  - `/oauth/authorize/status` returns 404 `expired` without the cookie, so another local process that learns the request id cannot fetch the code.
  - Test `TestStatusRequiresPageCookie`. Live: status without the cookie returned 404.
- **M5/M6.** Documented only, no code change (as instructed).
  - The Host/Origin checks and loopback binding remain the boundary against browsers.
  - Any local process running as the user can still start a request. The owner's approval plus the process line are the control.
- **M7.** The pending device request is persisted under the Pigeonhole home.
  - File: `device-<8-byte hash of base+account>.json`, mode 0600, written via tmp+rename.
  - It is deleted on approve, deny, expiry or other error, and kept when the client cancels.
  - A restarted bridge resumes the same request ("Still waiting for approval…"). If Pigeonhole restarted and forgot the request, the bridge starts a new one.
  - Local `initialize` was **not** implemented: the bridge would have to replay the handshake to the server after approval and keep the two sessions consistent. Persisting covers the client-timeout case without that risk.
  - Tests: `TestPendingDeviceRequestResumes` and a live check (restart resumed the same request id; file mode 0600; file gone after deny).
- **M8.** Test `TestRedirectEdgeCases`.
  - Refused at registration: `http://127.0.0.1@evil.example/`, `http://localhost.evil.example/`, `http://[::1]:x/`, a non-loopback host, https, a fragment, userinfo.
  - Accepted: 127.0.0.1, localhost, [::1].
  - Port, path or case mismatch at authorize gives 400 with no Location. A mismatch at token time gives `invalid_grant`.
- **M9.** Onboarding step 3:
  - Lists connected agents (live via SSE) and shows Finish once one is connected. Otherwise the button reads "Connect an agent later".
  - The manual token has its own Create button inside the collapsed Advanced section.

### Verification

- go vet, gofmt, `go test -race ./...`: all 16 packages pass. `CGO_ENABLED=0` build and `GOOS=linux` vet for peerproc/oauth also pass.
- tsc clean, vitest 46 passed, pnpm build ok.
- cargo fmt --check, clippy `-D warnings` and cargo test (29) pass (target-t18). actionlint ok.
- i18n parity: the test in vitest covers the new kinds and the reuse result.
- Live on the demo home (ports were free; only my own sidecar was started and stopped):
  - Full OAuth round trip; curl was identified as `/usr/bin/curl`, Apple-signed.
  - Status without the cookie returned 404.
  - Refresh reuse: the old refresh token cut off the family (new access token 401, new refresh refused), and the audit shows `reuse`.
  - Device flow: process = the bridge binary (unsigned dev build); approve, initialize and list_projects all ok; restart resume ok.

### Concerns

- The process line is advisory. Any program the user runs can ask, and a signed app can be driven by another program.
- The bridge still prints the matching code for device requests even though the dialog no longer asks to compare it. This is harmless.
- The tombstone table grows by one row per refresh until expiry (30 days), then is pruned. Size is fine at single-user volume.

## Fix round 2

The WIP commit c33e366 holds the round's start. It was finished in the cloud session (Linux) in the commits that follow it.

### Important

- **N1. Signature anchoring** (`internal/peerproc`)
  - The signature is checked against `anchor apple`, which marks macOS platform binaries. It is also checked against `anchor apple generic` plus the Developer ID or Mac App Store certificate OIDs.
  - Requests report the trust level `developer_id`, `apple_system`, `untrusted_signature`, `unsigned` or `unknown`.
  - Signer and team are kept only for `developer_id`. A self-signed certificate that claims any name shows as `untrusted_signature`.
- **N2. System tools** (`app`)
  - The UI always shows the executable path.
  - An Apple-signed shell, interpreter or network tool shows as "macOS system tool: can be driven by any script". Other interpreters keep their trust label and add "runs any script it is given".
  - The approve dialog adds a hint: the process line is not a reason to approve.
  - The en/tr keys are in parity. The old `signedBy` and `unsigned` keys were removed.

### Minor

- **N3.** The authorize page sets the status cookie once, when the request is created.
  - A reload in the same browser still sends it.
  - Another process that replays the authorize URL reuses the request but gets no cookie. Test: `TestReplayedAuthorizeGetsNoStatusCookie`.
- **N4.** `keychain.DropLegacy` deletes any item in the bridge's service whose account lacks the `client:` prefix. These are left over from the earlier single-slot layout.
  - `stdioauth.Start` calls it as a best effort.
  - The Store interface gains `Accounts`.
  - Tests: `TestDropLegacy` and `TestStartDropsLegacyKeychainItem`, both on the in-memory store. The darwin round-trip test uses a random throwaway service.
- **N5. Robustness and the PID race**
  - NULL checks were added to the CF and Security calls in peerproc and keychain, plus a type check on Keychain results and bounds on `proc_listallpids`.
  - Socket matching compares both addresses as well as the ports (WIP).
  - The PID race is documented in `identify`. There is no public API for another process's audit token, so the process start time is read before and after the checks, and a change gives `unknown`.

### Verification

- Done on Linux:
  - go vet, gofmt and `go test -race ./...` all pass.
  - tsc, vitest (49 passed) and `pnpm build` all pass.
- **Not compiled or run here:** the darwin cgo code (`peerproc_darwin.go`, `keychain_darwin.go`) and their tests. Run these on the Mac:
  - `go test -race ./internal/peerproc ./internal/keychain`
  - `cargo test`
  - one live OAuth request from curl, which should show as a system tool
