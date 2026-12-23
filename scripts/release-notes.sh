#!/usr/bin/env bash
# Prints the GitHub Release notes for one version: the bullets of the "### Highlights"
# section of that version's CHANGELOG.md entry, the install notes and a link to the full
# changelog at the tag. Used by .github/workflows/release.yml; run it locally to preview.
#
#   bash scripts/release-notes.sh 0.0.1 [CHANGELOG.md] [owner/repo]
#
# Fails if the version has no "## [X.Y.Z]" entry, or if its Highlights section is missing or
# has more than 6 bullets (the release page stays short; details live in CHANGELOG.md).
set -euo pipefail

VERSION="${1:?usage: release-notes.sh <version> [changelog] [owner/repo]}"
CHANGELOG="${2:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)/CHANGELOG.md}"
REPO="${3:-${GITHUB_REPOSITORY:-furkanmeclis/pigeonhole}}"

if ! grep -qF "## [$VERSION]" "$CHANGELOG"; then
  echo "CHANGELOG.md has no '## [$VERSION]' entry (rename [Unreleased] first, see docs/RELEASING.md)" >&2
  exit 1
fi

# Top-level "- " bullets (with their indented continuation lines) under "### Highlights",
# inside the "## [VERSION]" entry only.
highlights="$(awk -v head="## [$VERSION]" '
  index($0, head) == 1 { inver = 1; next }
  inver && /^## /      { exit }
  inver && /^### /     { inhl = ($0 ~ /^### Highlights[[:space:]]*$/); next }
  inver && inhl && /^(- |  +[^ ])/ { print }
' "$CHANGELOG")"

count="$(printf '%s\n' "$highlights" | grep -c '^- ' || true)"
if [ "$count" -eq 0 ]; then
  echo "The [$VERSION] entry of CHANGELOG.md has no '### Highlights' bullets" >&2
  exit 1
fi
if [ "$count" -gt 6 ]; then
  echo "The [$VERSION] Highlights have $count bullets; keep them to 6 or fewer" >&2
  exit 1
fi

cat <<EOF
$highlights

**Install:** on macOS, pick the Apple Silicon (\`_aarch64.dmg\`) or Intel (\`_x64.dmg\`) disk image.
On Windows, run \`_x64-setup.exe\`; it is not code-signed, so if SmartScreen warns choose *More info → Run anyway*.

Full changelog: https://github.com/$REPO/blob/v$VERSION/CHANGELOG.md
EOF
