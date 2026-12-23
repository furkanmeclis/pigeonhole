# Releasing Pigeonhole

All builds happen on GitHub Actions. Nothing is built, signed or notarized on a local machine.

- [`.github/workflows/ci.yml`](../.github/workflows/ci.yml) is the pull request gate (jobs
  `sidecar` and `app`, plus `windows`, which is not a required check yet).
- [`.github/workflows/release.yml`](../.github/workflows/release.yml) builds macOS once per
  architecture (job `macos`: `aarch64-apple-darwin` and `x86_64-apple-darwin`, both on the Apple
  Silicon runner, x86_64 cross-compiled) and the Windows x64 installer (job `windows`) in parallel:
  - **Tag push `vX.Y.Z`:** signed, notarized and stapled Mac builds and an updater-signed Windows
    installer. When all three pass, job `release` creates a **draft** GitHub Release named
    `Pigeonhole X.Y.Z` with exactly these files (the job fails on anything else, so no sidecar
    binaries or other stray files reach the release):

    | File                                         | What it is                                   |
    |----------------------------------------------|----------------------------------------------|
    | `Pigeonhole_X.Y.Z_aarch64.dmg`               | macOS, Apple Silicon                         |
    | `Pigeonhole_X.Y.Z_x64.dmg`                   | macOS, Intel                                 |
    | `Pigeonhole_X.Y.Z_x64-setup.exe`             | Windows 10/11 x64, per-user NSIS installer   |
    | `Pigeonhole_X.Y.Z_{aarch64,x64}.app.tar.gz` + `.sig` | macOS update bundles (in-app updater) |
    | `Pigeonhole_X.Y.Z_x64-setup.exe.sig`         | Windows update signature (the installer is the update) |
    | `latest.json`                                | Update manifest: `darwin-aarch64`, `darwin-x86_64`, `windows-x86_64` |

    The release notes are short: the `### Highlights` bullets of the version's `CHANGELOG.md`
    entry, two install lines and a link to the full changelog at the tag
    ([`scripts/release-notes.sh`](../scripts/release-notes.sh)). There is no generated commit list.
  - **Manual run** (*Actions → Release → Run workflow*): unsigned DMGs and installer uploaded as
    workflow artifacts only. No secrets are used, no release is created, no updater files.
  - **Windows:** there is no Windows code-signing certificate, so the installer is not
    Authenticode-signed and SmartScreen warns on first run; the release notes say so. The updater
    signature (`.exe.sig`) is made with the same `TAURI_SIGNING_PRIVATE_KEY`. Adding a certificate
    later means setting `bundle.windows.certificateThumbprint` or a `signCommand` in
    `app/src-tauri/tauri.windows.conf.json` and the matching secrets.

## One-time setup

> **Shortcut:** `scripts/release-secrets.sh` does steps 1–4 for you. It keeps every
> value in your login Keychain under `pigeonhole/<name>` (account `pigeonhole`) — the
> backup of record, since GitHub secrets cannot be read back — and copies them to
> Actions secrets. Values are read with hidden prompts and never printed.
>
> ```bash
> scripts/release-secrets.sh store-apple      # .p12, identity, App Store Connect API key
> scripts/release-secrets.sh gen-updater-key  # updater key pair; writes the public key into tauri.conf.json
> scripts/release-secrets.sh push             # Keychain -> GitHub Actions secrets
> scripts/release-secrets.sh status
> ```
>
> Commit the public key change after `gen-updater-key`. Never regenerate the updater key
> after the first release: installed copies would stop accepting updates.

### 1. Apple Developer ID certificate

You need a paid Apple Developer account and a **Developer ID Application** certificate.

1. Create the certificate in Xcode (*Settings → Accounts → Manage Certificates → + →
   Developer ID Application*) or at <https://developer.apple.com/account/resources/certificates>.
2. In **Keychain Access**, find *Developer ID Application: Your Name (TEAMID)*, expand it, select
   the certificate **and** its private key, then *File → Export Items…* as `pigeonhole.p12` with a
   strong password.
3. Find the exact identity string:

   ```sh
   security find-identity -v -p codesigning
   # 1) ABC123... "Developer ID Application: Your Name (TEAMID)"
   ```

### 2. App Store Connect API key for notarization

Notarization authenticates with an API key, not an Apple ID password, so it can be revoked on
its own at any time.

1. Open <https://appstoreconnect.apple.com/access/integrations/api> → *Team Keys*
   (request access first if asked; only the Account Holder can).
2. Generate a key named `pigeonhole-notarize` with role **Developer**.
3. Note the **Issuer ID** (above the list) and the **Key ID**, and download
   `AuthKey_<KeyID>.p8`. It can be downloaded once only.

### 3. Updater signing key

The in-app updater only installs updates signed with this key. **If you lose the private key,
existing installs can never update again.** Back it up in your password manager.

```sh
cd app
pnpm tauri signer generate -w ~/.tauri/pigeonhole.key
```

This writes `~/.tauri/pigeonhole.key` (private) and `~/.tauri/pigeonhole.key.pub` (public) and
asks for a password.

Put the **public** key and the update endpoint into `app/src-tauri/tauri.conf.json`:

```json
"plugins": {
  "updater": {
    "pubkey": "<contents of ~/.tauri/pigeonhole.key.pub>",
    "endpoints": [
      "https://github.com/furkanmeclis/pigeonhole/releases/latest/download/latest.json"
    ]
  }
}
```

Commit that through a pull request. The release workflow refuses to build a signed release
while the `REPLACE_WITH_…` placeholder is still there.

### 4. GitHub secrets

| Secret                                | What it is                                                         |
|---------------------------------------|--------------------------------------------------------------------|
| `APPLE_CERTIFICATE`                   | The exported `.p12`, base64-encoded                                |
| `APPLE_CERTIFICATE_PASSWORD`          | Password you set when exporting the `.p12`                         |
| `APPLE_SIGNING_IDENTITY`              | Full identity, e.g. `Developer ID Application: Your Name (TEAMID)` |
| `APPLE_API_ISSUER`                    | Issuer ID of the App Store Connect API key (UUID)                  |
| `APPLE_API_KEY`                       | Key ID of the API key (10 characters)                              |
| `APPLE_API_KEY_P8`                    | The downloaded `AuthKey_<KeyID>.p8`, base64-encoded                |
| `TAURI_SIGNING_PRIVATE_KEY`           | Contents of `~/.tauri/pigeonhole.key`                              |
| `TAURI_SIGNING_PRIVATE_KEY_PASSWORD`  | Password of the updater key                                        |

Set them with the GitHub CLI from the repository folder. Each `gh secret set` without `--body`
prompts for the value, so it does not end up in your shell history:

```sh
base64 -i pigeonhole.p12 | gh secret set APPLE_CERTIFICATE
gh secret set APPLE_CERTIFICATE_PASSWORD
gh secret set APPLE_SIGNING_IDENTITY
gh secret set APPLE_API_ISSUER
gh secret set APPLE_API_KEY
base64 -i AuthKey_XXXXXXXXXX.p8 | gh secret set APPLE_API_KEY_P8
gh secret set TAURI_SIGNING_PRIVATE_KEY < ~/.tauri/pigeonhole.key
gh secret set TAURI_SIGNING_PRIVATE_KEY_PASSWORD
```

Then delete `pigeonhole.p12` and the `.p8` from disk (keep a copy in your password manager).

The Tauri CLI imports `APPLE_CERTIFICATE` into a temporary keychain on the runner by itself. It
signs the app and the bundled `pigeonholed` sidecar with hardened runtime, then notarizes and staples
the app. The workflow then checks all of this with `codesign`, `spctl` and `xcrun stapler`.

### 5. Protect `main`

Run once after the repository exists. This requires a pull request with one approval (code
owner), the `sidecar` and `app` checks, resolved conversations and an up-to-date branch. Direct
pushes and force pushes are blocked. Repository admins can bypass the rules for their own pull
requests (GitHub does not let you approve your own pull request).

```sh
gh api -X POST repos/furkanmeclis/pigeonhole/rulesets --input - <<'JSON'
{
  "name": "main",
  "target": "branch",
  "enforcement": "active",
  "conditions": { "ref_name": { "include": ["~DEFAULT_BRANCH"], "exclude": [] } },
  "bypass_actors": [
    { "actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "pull_request" }
  ],
  "rules": [
    { "type": "deletion" },
    { "type": "non_fast_forward" },
    { "type": "required_linear_history" },
    {
      "type": "pull_request",
      "parameters": {
        "required_approving_review_count": 1,
        "dismiss_stale_reviews_on_push": true,
        "require_code_owner_review": true,
        "require_last_push_approval": false,
        "required_review_thread_resolution": true
      }
    },
    {
      "type": "required_status_checks",
      "parameters": {
        "strict_required_status_checks_policy": true,
        "required_status_checks": [
          { "context": "sidecar" },
          { "context": "app" }
        ]
      }
    }
  ]
}
JSON
```

`actor_id: 5` is the built-in *Admin* repository role. `bypass_mode: pull_request` means admins
can merge their own pull requests without an approval, but still only through a pull request.

Also enable, under *Settings → Code security*: private vulnerability reporting, Dependabot alerts
and Dependabot security updates.

## Cutting a release

1. **Bump the version** on a branch. The version lives in two files that must match:
   `app/src-tauri/tauri.conf.json` and `app/package.json`. From the repository root:

   ```sh
   V=0.0.1
   git switch -c release/v$V
   for f in app/src-tauri/tauri.conf.json app/package.json; do
     jq --arg v "$V" '.version = $v' "$f" > "$f.tmp" && mv "$f.tmp" "$f"
   done
   ```

   Optionally keep `version` in `app/src-tauri/Cargo.toml` in step (the bundle uses the
   `tauri.conf.json` value).

2. **Update `CHANGELOG.md`:** rename *Unreleased* to `[X.Y.Z] - YYYY-MM-DD` and add a fresh,
   empty *Unreleased* section. The entry must start with a `### Highlights` section of 1–6 short
   bullets (3–6 is the aim): they become the release notes and the in-app update notes. The
   workflow stops before building if they are missing. Preview the notes with
   `bash scripts/release-notes.sh X.Y.Z`.

   Optionally add the Turkish notes for the website in `site/src/data/changelog.tr.md` in the
   same pull request. Without them the Turkish changelog page shows the English notes for that
   version.

   Check `release/required-update.json` too: it is `null` unless older installs must update. See
   [Requiring an update](#requiring-an-update).

3. **Open a pull request**, let CI pass and merge it:

   ```sh
   git commit -s -am "chore(release): v$V"
   git push -u origin release/v$V
   gh pr create --fill
   ```

4. **Tag the merge commit on `main`** and push the tag:

   ```sh
   git switch main && git pull
   git tag -a v$V -m "Pigeonhole v$V"
   git push origin v$V
   ```

   The workflow fails early if the tag does not match both version files.

5. **Review the draft.** When the *Release* workflow is green, open the draft release. It
   should list the two DMGs, the `_x64-setup.exe` and the updater files from the table above, and
   nothing else; the notes are the highlights, the install lines and the changelog link. Check
   that `latest.json` lists `darwin-aarch64`, `darwin-x86_64` and `windows-x86_64`. Download each
   DMG and test it on a Mac of that kind (or at least one under Rosetta for the Intel one), and
   the installer on Windows.

6. **Publish** the draft. Only a published, non-prerelease release is served by
   `https://github.com/furkanmeclis/pigeonhole/releases/latest/download/latest.json`, so
   publishing is what ships the update to existing installs: installed apps see it at their
   next check (at start and every 6 hours) and offer it on their Updates page.

7. **The website follows by itself.** Publishing the release runs the *Pages* workflow, which
   rebuilds the site with the new version's download links and changelog. Check
   <https://furkanmeclis.github.io/pigeonhole/> once it is green.

If the workflow fails after the draft was created, delete the draft and the tag, fix the problem
through a pull request and tag again. Never publish a draft from a failed run.

## Requiring an update

Ordinary releases are offered, never forced. When older versions must not go on (a security
problem, a WhatsApp change, data at risk), set the oldest version that may still run and the reason
the owner sees, in English and Turkish, in `release/required-update.json`:

```json
{
  "minimum_version": "0.0.9",
  "reason": {
    "en": "Versions before 0.0.9 can lose messages after a change in WhatsApp.",
    "tr": "0.0.9 öncesi sürümler WhatsApp'taki bir değişiklikten sonra mesaj kaçırabiliyor."
  }
}
```

- Put it in the pull request of the release. `scripts/update-policy.sh` checks it and the workflow
  copies it into `latest.json`; preview it with `bash scripts/update-policy.sh X.Y.Z`.
- **Leave it in place for later releases.** It is a minimum, not a flag on one release: if 0.0.10
  drops it, somebody still on 0.0.2 is no longer required to update.
- Installs below the minimum see it at their next check (at start and every 6 hours). They stop
  the background service, so agents are disconnected, and show only the reason, the update and a
  link to the releases page. They remember it, also offline, until they are updated or a check
  finds a release without it.
- To take it back, publish a release with `"minimum_version": null`, or edit the `latest.json`
  asset of the current release and remove `required`.
- 0.0.1 does not know about it and cannot be required to update.

### Releases that cannot be undone

A new migration in `sidecar/internal/store/migrations/` makes a release one-way: older versions
refuse to open the upgraded database. This needs no setting. `latest.json` carries the database
version (`schema_version`), and the Updates page warns before installing. If somebody installs an
older version anyway, it shows which version last used the data and offers the update. An upgrade
of the WhatsApp session database (`wa.db`, by a newer whatsmeow) is caught the same way, but there is
no warning before the update: mention it in the highlights.

0.0.1 has neither: on newer data it stays on "Starting Pigeonhole…".

To really go back, quit Pigeonhole, install the old version and replace `app.db` in the data folder
with the copy from `backups/` made before the update (delete `app.db-wal` and `app.db-shm`). Everything
stored since then is lost.

## Test builds

*Actions → Release → Run workflow* and choose the branch. The build is unsigned and not
notarized; the two DMGs and the Windows installer are attached to the workflow run as artifacts
(`pigeonhole-X.Y.Z-unsigned-macos-aarch64`, `…-macos-x64`, `…-windows-x64`) for 14 days.
Unsigned Mac builds need a right-click → *Open* the first time; SmartScreen asks for *More info →
Run anyway* on Windows. Signing and notarization run only on a tag push.
