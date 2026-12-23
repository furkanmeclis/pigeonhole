#!/usr/bin/env bash
# Prints what latest.json says about an update besides its files, as one JSON object:
#
#   schema_version  the database version of this release (its newest sidecar migration). Installed
#                   apps use it to warn that they cannot go back.
#   required        only if release/required-update.json sets a minimum_version: installs below
#                   it are locked until they update. See docs/RELEASING.md.
#
#   bash scripts/update-policy.sh 0.0.9 [required-update.json]
#
# Used by .github/workflows/release.yml; fails if the file is not valid for this version.
set -euo pipefail

VERSION="${1:?usage: update-policy.sh <version> [required-update.json]}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
FILE="${2:-$ROOT/release/required-update.json}"

fail() {
  echo "$FILE: $1" >&2
  exit 1
}

schema="$(ls "$ROOT"/sidecar/internal/store/migrations/*.sql \
  | sed -E 's|.*/0*([0-9]+)_[^/]*$|\1|' | sort -n | tail -n 1)"

jq -e 'type == "object" and has("minimum_version")' "$FILE" > /dev/null \
  || fail "not a JSON object with minimum_version (null when no update is required)"
min="$(jq -r '.minimum_version // ""' "$FILE")"

if [ -z "$min" ]; then
  jq -n --argjson schema "$schema" '{schema_version: $schema}'
  exit 0
fi

[[ "$min" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "minimum_version '$min' is not X.Y.Z"
# Installing this release must satisfy the minimum, or the app would stay locked.
jq -en --arg min "$min" --arg v "$VERSION" \
  'def n: split(".") | map(tonumber); ($min | n) <= ($v | split("-")[0] | n)' > /dev/null \
  || fail "minimum_version $min is newer than this release ($VERSION)"
for lang in en tr; do
  jq -e --arg l "$lang" '.reason[$l] | type == "string" and test("\\S") and length <= 600' "$FILE" > /dev/null \
    || fail "reason.$lang must be 1 to 600 characters"
done

jq --argjson schema "$schema" \
  '{schema_version: $schema, required: {minimum_version, reason: {en: .reason.en, tr: .reason.tr}}}' "$FILE"
