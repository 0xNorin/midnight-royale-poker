# Midnight Royale Dedicated VPS Deployment

Clean, minimal, hardened single-purpose Linux deployment for `play.0xnorin.app`:

- **Port 22 (`mrssh`)**: Serves the full Midnight Royale game over SSH (up to 256 concurrent sessions, `CAP_NET_BIND_SERVICE` as unprivileged locked user `mrssh`, read-only systemd sandbox, persistent Ed25519 host key in `/etc/midnight-royale/host_ed25519`).
- **Port 2222 (`sshd`)**: Key-only admin SSH (`ubuntu` only, `PasswordAuthentication no`, `fail2ban` protected).
- **Ports 80/443 (`caddy`)**: Automatic Let's Encrypt HTTPS + zero-buffering SSE reverse proxy to `mrssh`'s loopback audio bridge (`127.0.0.1:22223`), optional loopback Profile & High Scores HTTP API (`127.0.0.1:22224`: `/api/profile/*`, `/api/highscores*`, `/highscores`), and static `mraudio` helper downloads at `/downloads/`.
- **Automation**:
  - `unattended-upgrades`: automatic OS security & Caddy updates (with unattended 04:00 UTC reboot when needed).
  - `mr-healthcheck.timer`: verifies SSH banner on `:22` and audio bridge `/api/info` every 2 minutes, auto-restarting `mrssh` on failure.
  - `/usr/local/sbin/mr-update.sh`: atomic, SHA-256-verified release updater with `-validate-assets`, healthcheck, and automatic rollback (swaps `/opt/midnight-royale/current` symlink only; never touches `/var/lib/midnight-royale/`).

## Pushing a new release

From `terminal-ui/`:

```bash
make release-open
MR_VPS_HOST=play.0xnorin.app bash deploy/vps/deploy-to-vps.sh
```

Note: `deploy-to-vps.sh` updates the release binary/sound-pack symlink only. Systemd unit or drop-in changes are installed explicitly on the host.

## Enabling optional SSH Player Profiles (Save Code)

Player profiles are **off by default** (`MR_PROFILE_DB` unset). Rehearse the steps below on staging before enabling in production and announce the brief restart since existing SSH sessions are transient.

### 1. Install the narrow systemd drop-in

Copy [`mrssh-profiles.conf`](mrssh-profiles.conf) to `/etc/systemd/system/mrssh.service.d/profiles.conf` and reload systemd. This keeps `ProtectSystem=strict`, `ProtectHome=yes`, and `UMask=0077` intact while granting write access solely to `/var/lib/midnight-royale` (outside `/opt/midnight-royale/current` and releases) and binding the optional Profile & High Scores API to `127.0.0.1:22224` (proxied by [`Caddyfile`](Caddyfile)):

```bash
sudo install -d -m 0755 /etc/systemd/system/mrssh.service.d
sudo install -m 0644 mrssh-profiles.conf /etc/systemd/system/mrssh.service.d/profiles.conf
sudo systemctl daemon-reload
```

### 2. Explicit one-time database initialization

`mrssh` fails closed in guest-only mode (`Saves unavailable · Guest only`) if `MR_PROFILE_DB` is missing or uninitialized — it never silently creates an empty database on startup. Initialize once as the `mrssh` service user:

```bash
sudo install -m 0755 mr-profile-ops.sh /usr/local/sbin/mr-profile-ops.sh
sudo /usr/local/sbin/mr-profile-ops.sh init
```

Verify effective configuration, restart `mrssh.service`, and verify ownership/permissions (`0700` directory, `0600` SQLite file):

```bash
systemctl show mrssh.service -p StateDirectory -p Environment
sudo systemctl restart mrssh.service
sudo /usr/local/sbin/mr-profile-ops.sh status
```

Publish the verified SSH host fingerprint in player instructions:

```bash
ssh-keygen -lf /etc/midnight-royale/host_ed25519.pub
```

### 3. Nightly online backups, deletion replay & restore rehearsal

Never copy live SQLite/WAL files directly. Schedule nightly backups using SQLite's online backup API + `PRAGMA integrity_check` + `PRAGMA foreign_key_check`, encrypt off-host using credentials stored **outside** the `mrssh` service, and retain encrypted backups for at most **30 days**:

```bash
sudo /usr/local/sbin/mr-profile-ops.sh backup /var/backups/midnight-royale
```

Rehearse restoration into an isolated scratch directory (replaying `profiles.sqlite.deletions.log` and 365-day expiry so deleted profiles cannot resurrect):

```bash
sudo /usr/local/sbin/mr-profile-ops.sh rehearse-restore \
  /var/backups/midnight-royale/profiles-<timestamp>.sqlite
```

### 4. Inactivity expiry purge (dry-run first)

Start in dry-run mode on staging, inspect counts, then schedule daily bounded active purges:

```bash
sudo /usr/local/sbin/mr-profile-ops.sh purge          # dry-run (default)
sudo /usr/local/sbin/mr-profile-ops.sh purge --apply  # deletes expired unreserved profiles
```

### 5. Independent monitoring & safe rollback

- Keep `mr-profile-ops.sh status` monitoring **independent** of `mr-healthcheck.sh` so disk exhaustion never causes a `mrssh.service` restart loop. Track DB/WAL size, free disk space, last successful backup age, write latency, and alert log lines (`mrssh ALERT:`).
- **Rollback:** either remove `/etc/systemd/system/mrssh.service.d/profiles.conf` + `systemctl daemon-reload && systemctl restart mrssh.service` (disabling saves while retaining data), or revert the `/opt/midnight-royale/current` release symlink (older binaries ignore `MR_PROFILE_DB`). Never automatically overwrite live data with an older backup during a binary rollback.
