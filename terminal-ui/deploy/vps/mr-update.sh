#!/usr/bin/env bash
# Atomic, SHA-256-verified server-side updater for Midnight Royale on VPS.
#
# Usage (as root on VPS):
#   mr-update.sh <staging_dir> <version>
#
# Expects <staging_dir> to contain:
#   - SHA256SUMS
#   - midnight-royale-ssh-<version>-linux-amd64.zip
#   - midnight-royale-mraudio-<version>-*.zip (optional, published to /opt/midnight-royale/downloads/)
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
DOWNLOADS="$BASE/downloads"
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

mkdir -p "$RELEASES" "$DOWNLOADS"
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

echo "=== 4. Updating /opt/midnight-royale/downloads/ (mraudio helpers) ==="
TMP_DL="$BASE/downloads.new.${STAMP}"
mkdir -p "$TMP_DL"
shopt -s nullglob
for f in "$STAGE"/midnight-royale-mraudio-"${VERSION}"-*.zip; do
  cp "$f" "$TMP_DL/"
done
if [ -n "$(ls -A "$TMP_DL")" ]; then
  ( cd "$TMP_DL" && LC_ALL=C sha256sum *.zip > SHA256SUMS )
  cat > "$TMP_DL/index.html" <<EOF
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>Midnight Royale ${VERSION} — mraudio Terminal Audio Helper</title>
<style>
  body { background:#0b0d16; color:#e6e8f2; font-family:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace; max-width:740px; margin:40px auto; padding:0 18px; line-height:1.55; }
  h1 { color:#7fd4e8; font-size:1.35rem; margin-bottom:.4rem; }
  a { color:#f5c542; text-decoration:none; }
  a:hover { text-decoration:underline; }
  code { background:#15192b; padding:2px 6px; border-radius:4px; color:#9ee493; }
  ul { list-style:none; padding:0; }
  li { background:#131728; border:1px solid #262d47; border-radius:8px; padding:10px 14px; margin:8px 0; }
  .note { color:#9aa3c2; font-size:.9rem; }
</style>
</head>
<body>
<h1>Midnight Royale ${VERSION} — mraudio Helper</h1>
<p class="note">Optional lightweight local audio helper for SSH play (no browser tab required). Unzip and run <code>mraudio https://play.0xnorin.app/ &lt;CODE&gt;</code>.</p>
<ul>
  <li><a href="midnight-royale-mraudio-${VERSION}-windows-amd64.zip">Windows 64-bit (windows-amd64.zip)</a></li>
  <li><a href="midnight-royale-mraudio-${VERSION}-linux-amd64.zip">Linux x86_64 (linux-amd64.zip)</a></li>
  <li><a href="midnight-royale-mraudio-${VERSION}-linux-arm64.zip">Linux ARM64 (linux-arm64.zip)</a></li>
  <li><a href="midnight-royale-mraudio-${VERSION}-darwin-arm64.zip">macOS Apple Silicon (darwin-arm64.zip)</a></li>
  <li><a href="midnight-royale-mraudio-${VERSION}-darwin-amd64.zip">macOS Intel (darwin-amd64.zip)</a></li>
  <li><a href="SHA256SUMS">SHA256SUMS</a></li>
</ul>
<p class="note"><a href="/">&larr; Back to browser audio receiver</a></p>
</body>
</html>
EOF
  chown -R root:caddy "$TMP_DL" 2>/dev/null || chown -R root:root "$TMP_DL"
  chmod 0755 "$TMP_DL"
  chmod 0644 "$TMP_DL/"*
  rm -rf "$DOWNLOADS.prev"
  [ -d "$DOWNLOADS" ] && mv "$DOWNLOADS" "$DOWNLOADS.prev"
  mv "$TMP_DL" "$DOWNLOADS"
  rm -rf "$DOWNLOADS.prev"
else
  rm -rf "$TMP_DL"
fi

echo "=== 5. Pruning old releases (keeping 3 most recent) ==="
ls -1dt "$RELEASES"/v* 2>/dev/null | tail -n +4 | xargs -r rm -rf

echo "=== Deploy complete: $(readlink -f "$CURRENT") ==="
