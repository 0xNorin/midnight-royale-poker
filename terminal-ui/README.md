# Midnight Royale 3.1.2

A heads-up five-card draw poker game for the terminal. Free, open source under
the MIT license, offline-first by default with optional Profile ID sync across
desktop and SSH.

## The free edition

Every collection is included in the game itself: all **36 characters** across
**Grand Riviera Hotel**, **Azure Palms Resort** and **Starlight Lodge**. Start
the game and the complete roster is playable locally with no account required.

## Artwork modes (SFW default & Check-in)

- **18+ in both modes; SFW by default (desktop and SSH):** Every launch opens
  the **Check-in** screen with **SFW · Safe for work** (`Covered artwork`)
  focused by default. SFW includes swimwear and masked adult scenes. Previously
  saved 18+ records or restored Save Codes never skip Check-in or silently
  enable NSFW.
- **Intentional opt-in for NSFW:** Viewing **NSFW · Not safe for work**
  (`Nudity & adult themes`, unmasked) requires explicitly selecting it on
  Check-in and separately confirming **I am 18+ · Continue**. Both modes are
  intended for adults aged 18+.
- **Single game package & identical rules:** Original scenes remain inside the
  same embedded artwork pack; SFW applies render-time opaque RGB-black masks and
  safe fail-closed fallbacks for unknown or unverified scenes without mutating
  shared artwork. Poker rules, unlocks, gallery progression, Royal Scores, and
  Save Codes are identical in both modes.

## Offline-first, optional sync, and privacy

- **Local desktop (default):** Makes **zero** DNS lookups, **zero** HTTP
  requests, **zero** background sync attempts, and creates **zero** upload
  queue. Progress, gallery unlocks (images 2–5), personal best Royal Scores, and
  display/audio preferences are saved locally in `save.json` (alongside the
  independent local 18+ confirmation in `adult-content.json` and minimal local
  diagnostics in `logs/app.log`). Existing installs upgrading with an older
  `profile.code` or queue also stay local until you opt in.
- **Hard offline override:** Pass `--offline` or set `MR_OFFLINE=1` to disable
  all online features for the session, including remembered sync, Profile online
  actions, and manual Online High Scores (`H`).
- **Optional Profile ID sync:** Available under **Profile** (`P`) after
  clearing the startup/18+ flow, or via `--profile <profile-id>` at launch.
  Uses `https://play.0xnorin.app` (overridable via `--profile-url` /
  `MR_PROFILE_URL`) with a single 16-character **Profile ID** (lowercase
  Crockford Base32, 80 random bits) as both your desktop sync key
  (`Authorization: Bearer <ProfileID>`) and your direct SSH login username
  (`ssh <profile-id>@play.0xnorin.app`). Enter a Nickname to create a profile
  (High Scores default to **Public** when a Nickname is set and can be toggled
  between **Public** and **Private** anytime inside Profile), or paste an
  existing Profile ID / `ssh <id>@play.0xnorin.app` command under
  **Switch Profile**.
- **What is transmitted & stored (only after opt-in):** The server stores an
  opaque 16-byte profile ID, a domain-separated SHA-256 digest of the Profile
  ID (never the plaintext ID in SQLite), optional arcade nickname (1–8 ASCII
  `A-Z0-9_-`), visibility (`public` by default when a nickname is set; toggle
  to `private` anytime under **Profile**), `created_at` / `last_active_at`
  timestamps, last collection/character ID, earned image IDs (`2–5`) with
  `earned_at` timestamps, and completed run records (`run_id`,
  collection/character ID, `score_version`, `roster_version`, `lost_hands`,
  `lost_stages`, server-computed Royal Score, `source` = `desktop`/`ssh`, and
  `completed_at` timestamp). Client IP is used in server memory only for rate
  limiting. Local sync files (`profile.sync.json`, `profile.code`, and
  `profile.outbox.json` while sync is enabled) are stored with `0600`
  permissions.
- **Retention:** Server default is **365 days of inactivity**
  (`MR_PROFILE_RETENTION_DAYS`, configurable by the server operator).
- **Manual Online High Scores (`H`):** Clearly marked online, performs only a
  read-only `GET /api/highscores` fetch, and never creates a profile or enables
  sync. Hall of Fame rankings are **SSH Verified only** — only profiles with
  **High scores: Public** that completed all 12 opponents over Wish SSH appear
  on the public leaderboard (desktop sync still saves your gallery and personal
  bests to your profile). Server-side 90-second run pacing prevents rapid
  automated score submissions.
- **Never uploaded:** Local display/audio preferences, `adult-content.json`,
  `logs/app.log`, pre-existing local-only `save.json` history or unapproved
  legacy queues, active hands/cards/chips/bets, plaintext Profile IDs in server
  storage, accounts, emails, OS usernames, hostnames, hardware IDs, or
  telemetry.
- **SSH play (`ssh play.0xnorin.app` / `ssh <profile-id>@play.0xnorin.app`):**
  User-initiated SSH connection that starts as an ephemeral **Guest** by
  default (zero server database rows created unless you create or attach a
  Profile ID), or auto-attaches your profile and shows a `Welcome back` banner
  when connecting with your 16-character Profile ID as the SSH username.

## Requirements

A TrueColor terminal of at least **100 × 35** cells. **104 × 40** or larger is
recommended.

## Install and run

> **Version note:** **3.1.2** restricts the public Hall of Fame to **SSH
> Verified only** runs (`runs.source = 'ssh'`), adds 90-second server-side run
> pacing to guard against rapid automated score updates, adds the Bayer
> wallpaper backdrop to the Settings screen, and refreshes the SSH lobby and
> Browser audio screen with the mahogany/brass Amiga frame, Bayer wallpaper,
> larger two-row colored keycap buttons, and a clickable OSC 8 **Ctrl+Click Open
> Browser** button. If you download a different version from GitHub Releases,
> replace `3.1.2` in the commands below with that version number.

### Play over SSH (no download)

```bash
ssh play.0xnorin.app
# Or reconnect directly with your 16-char Profile ID:
ssh <profile-id>@play.0xnorin.app
```

Players connecting to the hosted SSH server do not need to download a desktop
or server archive.

### Quick install scripts (0xnorin.app)

One-command installers read `https://0xnorin.app/downloads/stable.json`,
download the desktop ZIP for your platform, verify its SHA-256 checksum and
byte size, and unpack the versioned folder automatically:

- **macOS (Apple Silicon & Intel) and Linux (x86_64 & ARM64):**
  ```sh
  curl -fsSL https://0xnorin.app/install/midnight-royale.sh | sh
  ```
- **Windows 10/11 (PowerShell, 64-bit):**
  ```powershell
  irm https://0xnorin.app/install/midnight-royale.ps1 | iex
  ```

### Manual install from GitHub Releases

Download the matching desktop ZIP and `SHA256SUMS` from
**[https://github.com/0xNorin/midnight-royale-poker/releases/latest](https://github.com/0xNorin/midnight-royale-poker/releases/latest)**:

| Operating system & CPU | Desktop archive (`<version>` = release version, e.g. `3.1.2`) |
|---|---|
| Windows 10/11 (64-bit, x86_64) | `midnight-royale-<version>-windows-amd64.zip` |
| Linux (64-bit x86_64) | `midnight-royale-<version>-linux-amd64.zip` |
| Linux (64-bit ARM64 / aarch64) | `midnight-royale-<version>-linux-arm64.zip` |
| macOS (Apple Silicon) | `midnight-royale-<version>-darwin-arm64.zip` |
| macOS (Intel) | `midnight-royale-<version>-darwin-amd64.zip` |

- **OS/CPU check:** run `uname -sm` on Linux or macOS (`x86_64` → `amd64`,
  `arm64`/`aarch64` → `arm64`; `Darwin` → `darwin`, `Linux` → `linux`).
  Standard 64-bit Windows PCs use `windows-amd64`.
- **Desktop vs SSH server packages:** desktop players use
  `midnight-royale-<version>-<os>-<arch>.zip`. Archives named
  `midnight-royale-ssh-<version>-<os>-<arch>.zip` are only for self-hosting your
  own Wish SSH server (`mrssh` + verified `sound-pack` + `SSH.md`).

Keep the downloaded ZIP and `SHA256SUMS` in the same folder, verify the
checksum **before** unpacking, and replace `3.1.2` with the version you
downloaded if you choose a different release.

- **Linux (x86_64 or ARM64):**
  ```sh
  (
    set -eu
    VER="3.1.2"
    TARGET="linux-amd64"   # use "linux-arm64" on 64-bit ARM / aarch64
    PKG="midnight-royale-${VER}-${TARGET}"
    ZIP="${PKG}.zip"
    [ ! -e "$PKG" ] && [ ! -L "$PKG" ] || { echo "Choose a clean folder" >&2; exit 1; }
    HASH=$(awk -v f="$ZIP" '$2 == f && NF == 2 { h=$1; n++ } END { if (n != 1) exit 1; print h }' SHA256SUMS)
    printf '%s  %s\n' "$HASH" "$ZIP" | sha256sum -c -
    unzip "$ZIP"
    cd "$PKG"
    chmod +x midnight-royale
    ./midnight-royale
  )
  ```
- **macOS (Apple Silicon or Intel):**
  ```sh
  (
    set -eu
    VER="3.1.2"
    TARGET="darwin-arm64"  # use "darwin-amd64" on Intel Mac
    PKG="midnight-royale-${VER}-${TARGET}"
    ZIP="${PKG}.zip"
    [ ! -e "$PKG" ] && [ ! -L "$PKG" ] || { echo "Choose a clean folder" >&2; exit 1; }
    HASH=$(awk -v f="$ZIP" '$2 == f && NF == 2 { h=$1; n++ } END { if (n != 1) exit 1; print h }' SHA256SUMS)
    printf '%s  %s\n' "$HASH" "$ZIP" | shasum -a 256 -c -
    unzip "$ZIP"
    cd "$PKG"
    chmod +x midnight-royale
    ./midnight-royale
  )
  ```
  *(Binaries are independently distributed and not Apple-notarized; confirm
  only after verifying `SHA256SUMS`.)*
- **Windows 10/11 (PowerShell, 64-bit):**
  ```powershell
  & {
      $ErrorActionPreference = 'Stop'
      $ver = '3.1.2'
      $pkg = "midnight-royale-$ver-windows-amd64"
      $zip = "$pkg.zip"
      if (Test-Path -LiteralPath ".\$pkg") { throw "Choose a clean folder" }
      $pattern = "^[0-9a-f]{64}  $([regex]::Escape($zip))$"
      $rows = @(Select-String -LiteralPath .\SHA256SUMS -Pattern $pattern)
      if ($rows.Count -ne 1) { throw "Expected one checksum for $zip" }
      $actual = (Get-FileHash -LiteralPath ".\$zip" -Algorithm SHA256).Hash
      if ($actual -ne $rows[0].Line.Substring(0, 64)) { throw "SHA-256 mismatch for $zip" }
      Expand-Archive -LiteralPath ".\$zip" -DestinationPath .
      Push-Location -LiteralPath ".\$pkg"
      try { .\Start-Midnight-Royale.ps1 } finally { Pop-Location }
  }
  ```
- **Flags:** `--offline` (or `MR_OFFLINE=1`) blocks all network features;
  `--profile <id>` connects an online Profile ID at launch;
  `--profile-url <url>` (or `MR_PROFILE_URL`) overrides the optional sync and
  high scores server URL; `--renderer=direct|legacy` selects the pure-Go direct
  ANSI renderer (default on Unix) or legacy Bubble Tea renderer. Living scene
  FX profiles (`FULL`, `NORMAL`, `SPARSAM`, `OFF`) can be toggled in
  **Settings**.

## Build from source

Requires Go 1.27 or newer:

```bash
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o midnight-royale .
./midnight-royale --validate-assets   # verifies 180 scenes / 36 characters
```

Or run `make check` and `make build-all`.

## Optional SSH server (same codebase)

An optional Wish SSH server (`cmd/mrssh`) builds from the exact same codebase
and serves the full game over SSH (ephemeral guest sessions by default, with
optional private Save Code player profiles when `MR_PROFILE_DB` is configured;
muted by default, with optional local audio via **Browser**):

```bash
make build-all
make sound-pack        # builds SHA-256 verified sound pack in bin/sound-pack
make ssh-local         # connect via: ssh -p 22222 127.0.0.1
make ssh-local-audio   # adds optional browser audio on http://127.0.0.1:22223/
make parity            # verifies desktop/SSH build identity, dep isolation & parity tests
```

See [`docs/SSH.md`](docs/SSH.md) and [`docs/TESTING.md`](docs/TESTING.md) for details.

## Play

Pick a character and beat your opponents across four playable stages to unlock
the victory screen and gallery artwork. Press `F1` (or `?`) at any time for the
full in-game control and rules reference.

## License

MIT. See [`LICENSE`](LICENSE) and [`THIRD-PARTY-NOTICES.txt`](THIRD-PARTY-NOTICES.txt).

## Changelog

Full release history is published at
[https://0xnorin.app/midnight-royale/changelog/](https://0xnorin.app/midnight-royale/changelog/).
