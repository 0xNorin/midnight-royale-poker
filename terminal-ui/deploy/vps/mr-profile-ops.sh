#!/usr/bin/env bash
# Operational helper for Midnight Royale SSH Player Profiles (SQLite).
# Deliberately separate from mr-healthcheck.sh so disk exhaustion or backup
# issues NEVER trigger a systemd restart loop on mrssh.service.
#
# Usage:
#   mr-profile-ops.sh init
#   mr-profile-ops.sh backup <backup_dir>
#   mr-profile-ops.sh rehearse-restore <backup_file> [scratch_dir]
#   mr-profile-ops.sh purge [--apply]
#   mr-profile-ops.sh status [backup_dir]
set -euo pipefail

BIN="${MR_SSH_BIN:-/opt/midnight-royale/current/mrssh}"
DB_PATH="${MR_PROFILE_DB:-/var/lib/midnight-royale/profiles.sqlite}"
DEL_LOG="${MR_PROFILE_DELETION_LOG:-${DB_PATH}.deletions.log}"
RETENTION_DAYS="${MR_PROFILE_RETENTION_DAYS:-365}"
BACKUP_RETAIN_DAYS="${MR_BACKUP_RETAIN_DAYS:-30}"
SVC_USER="${MR_SSH_USER:-mrssh}"

run_as_svc() {
  if [ "$(id -u)" -eq 0 ] && id "$SVC_USER" >/dev/null 2>&1; then
    sudo -u "$SVC_USER" env \
      MR_PROFILE_DB="$DB_PATH" \
      MR_PROFILE_DELETION_LOG="$DEL_LOG" \
      MR_PROFILE_RETENTION_DAYS="$RETENTION_DAYS" \
      "$@"
  else
    env \
      MR_PROFILE_DB="$DB_PATH" \
      MR_PROFILE_DELETION_LOG="$DEL_LOG" \
      MR_PROFILE_RETENTION_DAYS="$RETENTION_DAYS" \
      "$@"
  fi
}

cmd="${1:-}"
shift || true

case "$cmd" in
  init)
    mkdir -p "$(dirname "$DB_PATH")"
    chmod 0700 "$(dirname "$DB_PATH")"
    if [ "$(id -u)" -eq 0 ] && id "$SVC_USER" >/dev/null 2>&1; then
      chown "$SVC_USER:$SVC_USER" "$(dirname "$DB_PATH")"
    fi
    run_as_svc "$BIN" -init-profile-db
    ;;

  backup)
    dst_dir="${1:?usage: $0 backup <backup_dir>}"
    mkdir -p "$dst_dir"
    chmod 0700 "$dst_dir"
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    out="$dst_dir/profiles-${stamp}.sqlite"
    t0="$(date +%s)"
    # Uses SQLite online backup API + PRAGMA integrity_check + foreign_key_check.
    # Never copy live SQLite/WAL files directly.
    env MR_PROFILE_DB="$DB_PATH" "$BIN" -backup-profile-db "$out"
    chmod 0600 "$out"
    # Optional off-host encryption hook: encrypt "$out" with age/gpg using
    # credentials stored OUTSIDE the mrssh service environment, upload off-host,
    # and enforce a maximum 30-day retention window on encrypted copies.
    find "$dst_dir" -maxdepth 1 -type f -name 'profiles-*.sqlite*' -mtime +"$BACKUP_RETAIN_DAYS" -delete || true
    t1="$(date +%s)"
    echo "backup OK: $out ($(stat -c %s "$out") bytes, $((t1 - t0))s)"
    ;;

  rehearse-restore)
    backup_file="${1:?usage: $0 rehearse-restore <backup_file> [scratch_dir]}"
    scratch="${2:-$(mktemp -d /tmp/mr-restore-rehearsal.XXXXXX)}"
    mkdir -p "$scratch"
    chmod 0700 "$scratch"
    t0="$(date +%s)"
    restored="$scratch/profiles.sqlite"
    cp "$backup_file" "$restored"
    chmod 0600 "$restored"
    # Replay deletion markers + 365-day expiry and verify integrity & foreign keys
    # using mrssh's built-in SQLite engine (zero external sqlite3 CLI required).
    env MR_PROFILE_DB="$restored" \
        MR_PROFILE_DELETION_LOG="$DEL_LOG" \
        MR_PROFILE_RETENTION_DAYS="$RETENTION_DAYS" \
        "$BIN" -replay-profile-deletions
    t1="$(date +%s)"
    echo "rehearse-restore OK: $restored ($((t1 - t0))s)"
    ;;

  purge)
    dry="true"
    if [ "${1:-}" = "--apply" ]; then
      dry="false"
    fi
    run_as_svc "$BIN" -purge-expired-profiles -purge-dry-run="$dry"
    ;;

  status)
    backup_dir="${1:-}"
    db_dir="$(dirname "$DB_PATH")"
    echo "db_path=$DB_PATH"
    if [ -f "$DB_PATH" ]; then
      echo "db_bytes=$(stat -c %s "$DB_PATH")"
    else
      echo "db_bytes=MISSING"
    fi
    if [ -f "${DB_PATH}-wal" ]; then
      echo "wal_bytes=$(stat -c %s "${DB_PATH}-wal")"
    else
      echo "wal_bytes=0"
    fi
    if [ -f "$DEL_LOG" ]; then
      echo "deletion_markers=$(wc -l < "$DEL_LOG")"
    else
      echo "deletion_markers=0"
    fi
    df -h "$db_dir" | awk 'NR==2 {print "disk_used_pct="$5" disk_avail="$4}'
    if [ -n "$backup_dir" ] && [ -d "$backup_dir" ]; then
      newest="$(ls -1t "$backup_dir"/profiles-*.sqlite* 2>/dev/null | head -n 1 || true)"
      if [ -n "$newest" ]; then
        age_sec=$(( $(date +%s) - $(stat -c %Y "$newest") ))
        echo "last_backup=$(basename "$newest") age_hours=$((age_sec / 3600))"
      else
        echo "last_backup=NONE"
      fi
    fi
    ;;

  *)
    echo "usage: $0 {init|backup <dir>|rehearse-restore <file> [scratch]|purge [--apply]|status [backup_dir]}" >&2
    exit 2
    ;;
esac
