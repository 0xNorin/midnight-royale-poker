#!/usr/bin/env bash
# One-command workstation deploy for Midnight Royale VPS.
#
# Usage:
#   MR_VPS_HOST=play.0xnorin.app bash deploy/vps/deploy-to-vps.sh
#
# Optional env vars:
#   MR_VPS_USER=ubuntu   MR_VPS_PORT=2222   MR_VPS_KEY=~/.ssh/id_ed25519
set -euo pipefail

cd "$(dirname "$0")/../.."

HOST="${MR_VPS_HOST:?set MR_VPS_HOST (e.g. play.0xnorin.app or VPS IP)}"
USER="${MR_VPS_USER:-ubuntu}"
PORT="${MR_VPS_PORT:-2222}"
KEY="${MR_VPS_KEY:-$HOME/.ssh/id_ed25519}"
VERSION="$(tr -d '\r\n' < VERSION)"
DIST="dist/open/v${VERSION}"

if [ ! -f "$DIST/SHA256SUMS" ] || [ ! -f "$DIST/midnight-royale-ssh-${VERSION}-linux-amd64.zip" ]; then
  echo "Building v${VERSION} release artifacts first..."
  bash scripts/build_open_release.sh
fi

SSH_OPTS=(-i "$KEY" -p "$PORT" -o BatchMode=yes -o StrictHostKeyChecking=accept-new)
REMOTE_STAGE="/tmp/mr-stage-${VERSION}-$$"

echo "=== Uploading v${VERSION} artifacts to ${USER}@${HOST}:${PORT} ==="
ssh "${SSH_OPTS[@]}" "${USER}@${HOST}" "mkdir -p '$REMOTE_STAGE'"
scp -i "$KEY" -P "$PORT" -o BatchMode=yes \
  "$DIST/SHA256SUMS" \
  "$DIST/midnight-royale-ssh-${VERSION}-linux-amd64.zip" \
  "$DIST"/midnight-royale-mraudio-"${VERSION}"-*.zip \
  "${USER}@${HOST}:${REMOTE_STAGE}/"

echo "=== Running atomic verified update on VPS ==="
ssh "${SSH_OPTS[@]}" "${USER}@${HOST}" "sudo /usr/local/sbin/mr-update.sh '$REMOTE_STAGE' '$VERSION' && rm -rf '$REMOTE_STAGE'"
echo "=== Live deploy v${VERSION} succeeded! ==="
