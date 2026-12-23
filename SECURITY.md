# Security Policy

Pigeonhole sits between AI agents and a personal WhatsApp account. Its whole purpose is to keep
agents inside the chats the user allowed. Reports that break that promise are the most valuable
contribution you can make.

## Supported versions

Only the latest release receives security fixes. Please update before reporting.

| Version        | Supported |
|----------------|-----------|
| Latest release | Yes       |
| Anything older | No        |

## Reporting a vulnerability

**Do not open a public issue, discussion or pull request for a security problem.**

Report it privately through GitHub Security Advisories:
<https://github.com/furkanmeclis/pigeonhole/security/advisories/new>

Please include:

- the Pigeonhole version and macOS version,
- what an attacker can do and what they need first (for example a valid agent token, a web page
  open in the user's browser, local code execution),
- steps to reproduce or a proof of concept,
- whether you plan to publish, and when.

Do not include real phone numbers, message content or tokens. Use test accounts and redact logs.

## In scope

- **Permission gate bypass.** An agent reads, receives or sends to a chat that is not in one of
  its projects, or acts outside its read/write permission.
- **Data from non-allowed chats exposed.** Message content, media, names or metadata from chats
  outside every project reaching an agent, the audit log, disk or the UI.
- **LID / phone number confusion** that lets an unknown or non-member identity through the gate.
- **Limit or kill-switch bypass.** Sending more than the configured rate limits, or sending while
  the kill switch is on.
- **Agent identity.** Acting as another agent, using a revoked token, or performing an action that
  is not written to the audit log. Changing or deleting audit entries.
- **Local API exposure.** The MCP server or control API reachable from a web page (DNS
  rebinding, missing `Host`/`Origin` checks, CORS) or from another machine.
- **Token leaks.** Agent tokens or the control token written to logs, crash output, the audit log
  or world-readable files.
- **File access.** `send_media` reading files outside the outbox folder (symlinks, `..`, races).
- **Update and supply chain.** Bypassing updater signature checks, or problems in release
  signing.

## Out of scope

- WhatsApp account restrictions or bans caused by using an unofficial client. This risk is
  documented and accepted by the user at setup.
- Attacks that need root, or full control of the user's macOS account.
- What an allowed agent does with data it is allowed to see.
- Vulnerabilities in WhatsApp itself, or in third-party dependencies with no Pigeonhole-specific
  impact. Report those upstream.

## Response targets

These are targets for a single-maintainer project, not guarantees.

| Step                                    | Target               |
|-----------------------------------------|----------------------|
| Acknowledge the report                  | 3 business days      |
| First assessment and severity           | 7 days               |
| Fix for critical / high severity        | 30 days              |
| Fix for medium / low severity           | Next regular release |

We will keep you updated, credit you in the advisory unless you prefer otherwise, and agree on a
disclosure date with you. Please give us a reasonable chance to ship a fix before publishing.

## Disclaimer

Pigeonhole is not affiliated with WhatsApp or Meta. It uses an unofficial client protocol and
can lead to account restrictions. Users are responsible for the consent of the people whose
chats they share with agents.
