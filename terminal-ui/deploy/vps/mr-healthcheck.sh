#!/usr/bin/env bash
# Verifies both the live SSH banner on port 22 and the local audio bridge.
# Used by mr-healthcheck.timer and post-deploy verification.
set -euo pipefail

BIN="/opt/midnight-royale/current/mrssh"
SSH_ADDR="${MR_SSH_ADDR:-127.0.0.1:22}"
AUDIO_URL="${MR_AUDIO_URL:-http://127.0.0.1:22223/api/info}"

fail() {
  echo "mr-healthcheck: FAIL — $*" >&2
  exit 1
}

[ -x "$BIN" ] || fail "missing executable $BIN"

if ! "$BIN" -listen "$SSH_ADDR" -healthcheck; then
  fail "SSH banner check failed on $SSH_ADDR"
fi

if ! curl -fsS --max-time 4 "$AUDIO_URL" | grep -q '"base_url"'; then
  fail "audio bridge /api/info check failed on $AUDIO_URL"
fi

echo "mr-healthcheck: OK (ssh=$SSH_ADDR audio=$AUDIO_URL)"
