#!/usr/bin/env bash
# Atomic, SHA-256-verified server-side updater for Midnight Royale on VPS.
#
# Usage (as root on VPS):
#   mr-update.sh <staging_dir> <version>
#
# Expects <staging_dir> to contain:
#   - SHA256SUMS
#   - midnight-royale-ssh-<version>-linux-amd64.zip
#
# Automatically rolls back to the previous release if healthcheck fails.
set -euo pipefail

if [ "$#" -lt 2 ]; then
  echo "usage: $0 <staging_dir> <version>" >&2
  exit 2
fi

STAGE="$1"
VERSION="$2"
BASE="/opt/midnight-royale"
RELEASES="$BASE/releases"
CURRENT="$BASE/current"
SSH_ZIP="midnight-royale-ssh-${VERSION}-linux-amd64.zip"

[ -f "$STAGE/SHA256SUMS" ] || { echo "missing $STAGE/SHA256SUMS" >&2; exit 1; }
[ -f "$STAGE/$SSH_ZIP" ] || { echo "missing $STAGE/$SSH_ZIP" >&2; exit 1; }

echo "=== 1. Verifying SHA-256 checksums ==="
( cd "$STAGE" && sha256sum --ignore-missing -c SHA256SUMS )

STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
TARGET="$RELEASES/v${VERSION}-${STAMP}"
TMP_EXTRACT="$(mktemp -d)"
trap 'rm -rf "$TMP_EXTRACT"' EXIT

echo "=== 2. Extracting and pre-flight validating $SSH_ZIP ==="
unzip -q "$STAGE/$SSH_ZIP" -d "$TMP_EXTRACT"
INNER="$TMP_EXTRACT/midnight-royale-ssh-${VERSION}-linux-amd64"
[ -f "$INNER/mrssh" ] || { echo "archive missing mrssh binary" >&2; exit 1; }
[ -f "$INNER/sound-pack/manifest.json" ] || { echo "archive missing sound-pack/manifest.json" >&2; exit 1; }
chmod 0755 "$INNER/mrssh"

"$INNER/mrssh" -validate-assets
"$INNER/mrssh" -build-info

mkdir -p "$RELEASES"
mv "$INNER" "$TARGET"
chown -R root:mrssh "$TARGET"
chmod 0755 "$TARGET" "$TARGET/mrssh" "$TARGET/sound-pack"
chmod 0644 "$TARGET/sound-pack/"*

PREV=""
if [ -L "$CURRENT" ]; then
  PREV="$(readlink -f "$CURRENT")"
fi

echo "=== 3. Atomic symlink swap + restart mrssh.service ==="
ln -sfn "$TARGET" "$CURRENT"
if ! systemctl restart mrssh.service || ! sleep 2 || ! /usr/local/sbin/mr-healthcheck.sh; then
  echo "ERROR: healthcheck failed after switching to $TARGET!" >&2
  if [ -n "$PREV" ] && [ -d "$PREV" ]; then
    echo "Rolling back to $PREV..." >&2
    ln -sfn "$PREV" "$CURRENT"
    systemctl restart mrssh.service || true
  fi
  exit 1
fi

echo "=== 4. Removing retired /opt/midnight-royale/downloads/ (if present) ==="
rm -rf "$BASE/downloads"

echo "=== 5. Pruning old releases (keeping 3 most recent) ==="
ls -1dt "$RELEASES"/v* 2>/dev/null | tail -n +4 | xargs -r rm -rf

echo "=== Deploy complete: $(readlink -f "$CURRENT") ==="
