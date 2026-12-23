#!/usr/bin/env bash
# Manage Pigeonhole's release secrets.
#
# Every secret is kept in the maintainer's login Keychain under a service named
# "pigeonhole/<name>" (account "pigeonhole"), which is the backup of record:
# GitHub Actions secrets are write-only and can never be read back.
# `push` copies the Keychain items into the repository's Actions secrets.
#
# Values are read with hidden prompts or from files, passed to `security` and
# `gh` via stdin only, and never printed.
#
# Usage:
#   scripts/release-secrets.sh store-apple     # prompt for Developer ID + App Store Connect API key
#   scripts/release-secrets.sh gen-updater-key # create the Tauri updater key pair
#   scripts/release-secrets.sh push            # Keychain -> GitHub Actions secrets
#   scripts/release-secrets.sh status          # which items exist (names only)
set -euo pipefail

REPO="${PIGEONHOLE_REPO:-furkanmeclis/pigeonhole}"
ACCOUNT="pigeonhole"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CONF="$ROOT/app/src-tauri/tauri.conf.json"

# keychain item name -> GitHub secret name
ITEMS=(
  "apple-certificate:APPLE_CERTIFICATE"
  "apple-certificate-password:APPLE_CERTIFICATE_PASSWORD"
  "apple-signing-identity:APPLE_SIGNING_IDENTITY"
  "apple-api-issuer:APPLE_API_ISSUER"
  "apple-api-key-id:APPLE_API_KEY"
  "apple-api-key-p8:APPLE_API_KEY_P8"
  "tauri-signing-private-key:TAURI_SIGNING_PRIVATE_KEY"
  "tauri-signing-private-key-password:TAURI_SIGNING_PRIVATE_KEY_PASSWORD"
)

die() { echo "error: $*" >&2; exit 1; }

kc_put() { # name, value on stdin
  swift "$ROOT/scripts/kc-put.swift" "pigeonhole/$1" "$ACCOUNT" "Pigeonhole release: $1" ||
    die "could not store pigeonhole/$1 in the Keychain"
  echo "stored pigeonhole/$1"
}

kc_get() { # name -> stdout
  security find-generic-password -a "$ACCOUNT" -s "pigeonhole/$1" -w 2>/dev/null
}

kc_has() { kc_get "$1" >/dev/null; }

ask_secret() { # prompt -> stdout
  local v
  read -r -s -p "$1: " v </dev/tty
  echo >&2
  printf '%s' "$v"
}

ask_plain() { # prompt -> stdout
  local v
  read -r -p "$1: " v </dev/tty
  printf '%s' "$v"
}

store_apple() {
  echo "Apple values. Nothing you type is echoed or logged."
  echo
  local p12
  p12="$(ask_plain "Path to your Developer ID Application .p12 export")"
  p12="${p12/#\~/$HOME}"
  [[ -f "$p12" ]] || die "file not found: $p12"
  base64 -i "$p12" | tr -d '\n' | kc_put apple-certificate

  ask_secret "Password of that .p12" | kc_put apple-certificate-password

  echo
  echo "Developer ID identities in your Keychain:"
  security find-identity -v -p codesigning | grep "Developer ID Application" || echo "  (none found; type it exactly as on the certificate)"
  ask_plain 'Signing identity, e.g. Developer ID Application: Your Name (TEAMID)' | kc_put apple-signing-identity

  echo
  echo "App Store Connect API key (Users and Access > Integrations > Team Keys, role Developer)."
  ask_plain "Issuer ID (UUID shown above the key list)" | kc_put apple-api-issuer
  ask_plain "Key ID (10 characters)" | kc_put apple-api-key-id
  local p8
  p8="$(ask_plain "Path to the downloaded AuthKey_<KeyID>.p8")"
  p8="${p8/#\~/$HOME}"
  [[ -f "$p8" ]] || die "file not found: $p8"
  grep -q 'BEGIN PRIVATE KEY' "$p8" || die "$p8 is not a .p8 private key"
  base64 -i "$p8" | tr -d '\n' | kc_put apple-api-key-p8
}

gen_updater_key() {
  if kc_has tauri-signing-private-key; then
    die "pigeonhole/tauri-signing-private-key already exists. Replacing it would break updates for installed copies; delete it by hand if you really mean to."
  fi
  command -v pnpm >/dev/null || die "pnpm not found"
  local pw pw2 dir
  pw="$(ask_secret "New password for the updater key")"
  pw2="$(ask_secret "Repeat password")"
  [[ "$pw" == "$pw2" ]] || die "passwords differ"
  [[ ${#pw} -ge 12 ]] || die "use at least 12 characters"
  dir="$(mktemp -d)"
  trap 'rm -P "$dir"/* 2>/dev/null; rm -rf "$dir"' EXIT
  (cd "$ROOT/app" && pnpm -s tauri signer generate --ci -w "$dir/pigeonhole.key" -p "$pw" >/dev/null)
  kc_put tauri-signing-private-key <"$dir/pigeonhole.key"
  printf '%s' "$pw" | kc_put tauri-signing-private-key-password

  local pub
  pub="$(tr -d '\n' <"$dir/pigeonhole.key.pub")"
  node -e '
    const fs = require("fs");
    const [conf, pub] = process.argv.slice(1);
    const j = JSON.parse(fs.readFileSync(conf, "utf8"));
    j.plugins.updater.pubkey = pub;
    fs.writeFileSync(conf, JSON.stringify(j, null, 2) + "\n");
  ' "$CONF" "$pub"
  echo "public key written to app/src-tauri/tauri.conf.json (commit it; it is not secret)"
}

push() {
  command -v gh >/dev/null || die "gh not found"
  local entry name secret missing=0
  for entry in "${ITEMS[@]}"; do
    name="${entry%%:*}"
    kc_has "$name" || { echo "missing in Keychain: pigeonhole/$name" >&2; missing=1; }
  done
  [[ $missing -eq 0 ]] || die "store the missing items first"
  for entry in "${ITEMS[@]}"; do
    name="${entry%%:*}"; secret="${entry##*:}"
    kc_get "$name" | gh secret set "$secret" --repo "$REPO" --body - >/dev/null
    echo "set $secret"
  done
}

status() {
  local entry name
  for entry in "${ITEMS[@]}"; do
    name="${entry%%:*}"
    if kc_has "$name"; then echo "ok       pigeonhole/$name"; else echo "missing  pigeonhole/$name"; fi
  done
  echo
  echo "GitHub secrets on $REPO:"
  gh secret list --repo "$REPO" 2>/dev/null || echo "  (could not list)"
}

case "${1:-}" in
  store-apple) store_apple ;;
  gen-updater-key) gen_updater_key ;;
  push) push ;;
  status) status ;;
  *) sed -n '2,17p' "$0"; exit 2 ;;
esac
