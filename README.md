<p align="center">
  <img src="docs/readme/header.webp" alt="Midnight Royale — players gathered around a card table on a moonlit terrace, in pixel art" width="100%">
</p>

<h1 align="center">Midnight Royale</h1>

<p align="center">
  <strong>Five-card draw after midnight, in your terminal.</strong><br>
  Thirty-six opponents, three collections, and a neon city that never asks you to go home.
</p>

<p align="center">
  <a href="https://0xnorin.app/midnight-royale/"><img alt="Download" src="https://img.shields.io/badge/download-0xnorin.app-e0407a?style=flat-square&labelColor=0b0d16"></a>
  <img alt="Version" src="https://img.shields.io/badge/version-3.1.0-7fd4e8?style=flat-square&labelColor=0b0d16">
  <a href="LICENSE"><img alt="License: MIT" src="https://img.shields.io/badge/license-MIT-9ee493?style=flat-square&labelColor=0b0d16"></a>
  <img alt="Platforms" src="https://img.shields.io/badge/platforms-windows%20%7C%20macOS%20%7C%20linux-8b93b8?style=flat-square&labelColor=0b0d16">
</p>

<p align="center">
  <a href="https://0xnorin.app/midnight-royale/">Play</a> ·
  <a href="https://github.com/0xNorin/midnight-royale-poker/releases/latest">Releases</a> ·
  <a href="https://play.0xnorin.app/highscores">High Scores</a> ·
  <a href="https://0xnorin.app/docs/">Manual</a> ·
  <a href="https://0xnorin.app/midnight-royale/changelog/">Changelog</a> ·
  <a href="https://0xnorin.app/docs/midnight-royale/about/licensing/">Licensing</a>
</p>

---

<p align="center">
  <img src="docs/readme/box-art.webp" alt="Midnight Royale box art — a neon game of chance, in the style of a 1980s big-box release" width="320">
</p>

Midnight Royale is a single-player card game that lives in your terminal — no
browser, no install wizard, no account, and strictly local by default. It makes
zero network calls unless you explicitly enable optional online Save Code sync
or manually open Online High Scores. You sit down at the table, play a few
hands, and somehow the hours get away from you.

It is written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea)
and a pure-Go direct ANSI frame encoder (`directterm`) that draws its
characters, living scene effects, and Amiga-inspired poker table as half-block
ANSI art, so a TrueColor terminal is the whole system requirement.

> **18+ (both modes)** — **SFW** is the default on Check-in and includes
> swimwear and masked adult scenes. **NSFW** (unmasked stylized pixel-art nudity
> and adult themes) requires an active choice on Check-in. No explicit sexual
> acts.

## The game

A game of five-card draw against thirty-six women in three collections:

| Collection | Setting |
|---|---|
| **Grand Riviera Hotel** | Neon lobbies, late check-outs, a casino floor that never closes |
| **Azure Palms Resort** | Tropical sunsets, a wooden pier, a pool at midnight |
| **Starlight Lodge** | Snow, warm light and a fire that has been burning for decades |

Each opponent plays her own game — some are reckless, some fold early, and one
or two will take your whole stack while smiling. Win a character run and her
artwork unlocks in the gallery. A **Royal Score** starts at 10,000 for every run
and is paid for with lost hands and stages, so the game is as much about
restraint as about nerve.

Everything is included: every collection, every character, every image. Progress,
personal bests and preferences are saved locally on your machine.

## Offline-first, optional sync, and privacy

Midnight Royale can be played in three distinct modes:

| Mode | Network behavior | Where progress lives |
|---|---|---|
| **Local desktop (default)** | Zero DNS lookups, zero HTTP requests, zero background sync, zero upload queue. | Local `save.json` on your device. |
| **Desktop + optional online sync** | Connects to `https://play.0xnorin.app` (or `--profile-url` / `MR_PROFILE_URL`) **only** after you explicitly opt in under **Profile** after completing startup. | Local `save.json` plus your private Save Code profile on the server. |
| **SSH (`ssh play.0xnorin.app` / `cmd/mrssh`)** | User-initiated SSH connection. Starts as an ephemeral **Guest** by default (zero server database rows created unless you create or enter a Save Code); optional browser audio stays opt-in. | In-memory for Guests, or your private Save Code profile if attached. |

- **No account, no automatic sign-up:** Desktop never creates a profile, syncs,
  or queues uploads without your explicit opt-in — including when upgrading from
  an older version that already has a `profile.code` or pending queue on disk,
  or if the sync preference file is unreadable. Existing local saves, codes, and
  old queues are preserved untouched; the game asks before uploading any older
  queue.
- **Hard offline override:** Pass `--offline` or set `MR_OFFLINE=1` to block all
  network access for the session, including remembered sync and manual online
  features (**Profile** online actions and **H: Online High Scores**).
- **Local files on desktop:** `save.json` (earned image IDs 2–5, completion
  flags, personal best Royal Scores, and local display/audio preferences),
  `adult-content.json` (independent local 18+ confirmation), `logs/app.log`
  (minimal local diagnostics; never logs Save Codes or secrets), and — only
  when you opt into or configure online sync — `profile.sync.json` (`0600`,
  remember-on-launch preference), `profile.code` (`0600`, local copy of your
  private Save Code), and `profile.outbox.json` (`0600`, temporary queue used
  only for milestones earned while sync is enabled and the server is unreachable).
- **Save Code role & server storage (only when opted in):** A 28-character
  random **Save Code** (140 bits of entropy) is your sole private bearer key
  (`Authorization: Bearer <SaveCode>`). The server stores only a domain-separated
  SHA-256 digest (`mr-save-v1/`), never the plaintext code. Keep it private —
  anyone with the code can play as you. When sync is enabled, the server stores
  an opaque 16-byte profile ID, the code digest, optional arcade nickname (1–8
  ASCII `A-Z0-9_-`), visibility (`private` by default; `public` requires a
  separate opt-in under **Profile → Manage**), `created_at` and `last_active_at`
  timestamps, last collection/character ID, earned gallery image IDs (`2–5`)
  with `earned_at` timestamps, and completed run records (`run_id`,
  collection/character ID, `score_version`, `roster_version`, `lost_hands`,
  `lost_stages`, server-computed Royal Score, `source` = `desktop`/`ssh`, and
  `completed_at` timestamp).
- **Manual Online High Scores (`H`):** Clearly labeled as online, performs only
  a read-only `GET /api/highscores` request, never creates a profile or enables
  sync, and is blocked under `--offline` / `MR_OFFLINE=1`. Only profiles that
  separately opted into **High scores: Public** and completed all 12 opponents
  in a collection appear publicly.
- **Logs, retention, pause vs deletion:** Client IP is used in server memory
  only for rate limiting (not stored in profile rows); Save Codes are never sent
  in URLs or logged by `mrssh` (standard reverse-proxy/service logs follow the
  host configuration). Server code defaults to **365 days of inactivity** before
  profile expiry (`MR_PROFILE_RETENTION_DAYS`, configurable by the server
  operator; returning with your Save Code or recording progress renews activity).
  Choosing **Profile → Manage → Turn off sync** stops timers and active sync
  immediately without deleting local progress, your Save Code, or the server
  profile. Choosing **Profile → Manage → Delete profile** (requiring Save Code
  re-entry) permanently deletes the online profile, earned images, and runs from
  the server (recording only the opaque profile ID in the server deletion
  recovery log so backups cannot resurrect it) while keeping your local
  `save.json` intact on desktop.
- **Never uploaded:** Local display/audio preferences (`reduced_motion`,
  `ascii`, `scroll_step`, `sound_effects`), local 18+ confirmation
  (`adult-content.json`), `logs/app.log`, pre-existing local-only `save.json`
  history or unapproved legacy queues, active hands/cards/chips/bets, plaintext
  Save Codes in server storage, email addresses, OS usernames, hostnames,
  hardware IDs, or analytics/telemetry.

<p align="center">
  <img src="docs/readme/title.webp" alt="Midnight Royale title screen — pixel-art wordmark in cyan and pink with a yellow Enter the Night button" width="49%">
  <img src="docs/readme/character-select.webp" alt="Character select — portraits of Amber, Bianca and Celeste with the prompt Choose your opponent" width="49%">
</p>
<p align="center">
  <img src="docs/readme/hand.webp" alt="A hand against Jenny — Amiga-inspired poker table with rounded pixel cards, woven discard backs, and Stage 1/4 indicator" width="49%">
  <img src="docs/readme/opponents.webp" alt="Opponent select for the Grand Riviera Hotel — Candy, Roxanne and Tiffany" width="49%">
</p>

## Play and install

The game needs a TrueColor terminal of at least **100 × 35** cells; 104 × 40 or
larger is recommended. A smaller window shows a resize hint instead of the table.
Press `F1` (or `?`) at any time for the full control and rules reference.

> **Version note:** **3.1.0** adds 180 living scenes, an Amiga-inspired poker
> table and modal chrome, a zero-alloc pure-Go direct ANSI renderer with
> hardware DECSTBM scrolling, and optional lazy-loaded Opus ambience loops over
> SSH browser audio (building on **3.0.0**'s retro pixel-art overhaul and
> **2.5.0**'s offline-first desktop default). If you download a different
> version from GitHub Releases, replace `3.1.0` in the commands below with that
> version number.

### Option 1 — Play over SSH (no download)

Connect directly to the hosted server — no desktop or server download is needed:

```bash
ssh play.0xnorin.app
```

### Option 2 — Quick install scripts (0xnorin.app)

One-command user-directory installers from
**[0xnorin.app/midnight-royale](https://0xnorin.app/midnight-royale/)** (no
administrator/sudo required; reads `https://0xnorin.app/downloads/stable.json`,
downloads the desktop ZIP for your platform, verifies its SHA-256 checksum and
byte size, and extracts the versioned archive folder automatically):

- **macOS (Apple Silicon & Intel) and Linux (x86_64 & ARM64):**
  ```sh
  curl -fsSL https://0xnorin.app/install/midnight-royale.sh | sh
  ```
- **Windows 10/11 (PowerShell, 64-bit):**
  ```powershell
  irm https://0xnorin.app/install/midnight-royale.ps1 | iex
  ```

### Option 3 — Manual install from GitHub Releases

Download the desktop ZIP for your operating system and CPU architecture — plus
the `SHA256SUMS` file — from
**[GitHub Releases (latest)](https://github.com/0xNorin/midnight-royale-poker/releases/latest)**:

| Operating system & CPU | Desktop archive (`<version>` = release version, e.g. `3.1.0`) |
|---|---|
| Windows 10/11 (64-bit, x86_64) | `midnight-royale-<version>-windows-amd64.zip` |
| Linux (64-bit x86_64 / Intel / AMD) | `midnight-royale-<version>-linux-amd64.zip` |
| Linux (64-bit ARM64 / aarch64) | `midnight-royale-<version>-linux-arm64.zip` |
| macOS (Apple Silicon, M-series) | `midnight-royale-<version>-darwin-arm64.zip` |
| macOS (Intel, x86_64) | `midnight-royale-<version>-darwin-amd64.zip` |

- **Check your OS and CPU:** on Linux or macOS, run `uname -sm` (`x86_64` →
  `amd64`, `arm64`/`aarch64` → `arm64`; `Darwin` → `darwin`, `Linux` → `linux`).
  Standard 64-bit Windows PCs use `windows-amd64`.
- **Desktop vs SSH server archives:** players should download a **desktop** ZIP
  (`midnight-royale-<version>-<os>-<arch>.zip`). Archives named
  `midnight-royale-ssh-<version>-<os>-<arch>.zip` contain the self-hosted Wish
  SSH server (`mrssh`) plus the browser sound pack and are only for running your
  own SSH server — if you play on `ssh play.0xnorin.app`, you do **not** need a
  server archive.

Place the downloaded ZIP and `SHA256SUMS` in the same folder, verify the
SHA-256 checksum **before** unpacking, then extract and start. Replace `3.1.0`
with the version you downloaded if you choose a different release.

#### Linux (x86_64 or ARM64)

```sh
(
  set -eu
  VER="3.1.0"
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

#### macOS (Apple Silicon or Intel)

```sh
(
  set -eu
  VER="3.1.0"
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

*(Builds are independently distributed and not Apple-notarized; confirm only
for the verified binary after checking `SHA256SUMS`.)*

#### Windows 10/11 (PowerShell, 64-bit)

```powershell
& {
    $ErrorActionPreference = 'Stop'
    $ver = '3.1.0'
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

## Build from source

Requires Go 1.27 or newer. No external artwork tools or network access are
required once Go module dependencies are cached.

```bash
cd terminal-ui
make check            # gofmt, go vet, go test, portable pack check, --validate-assets
make build-all        # builds bin/midnight-royale and bin/mrssh
```

Or run Go directly without `make`:

```bash
cd terminal-ui
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o midnight-royale .
./midnight-royale --validate-assets   # verifies 180 scenes / 36 characters
```

There is exactly one build: everything in this tree is the free MIT edition,
and `terminal-ui/VERSION` is the single authoritative version source.

An optional single-codebase Wish SSH server (`cmd/mrssh`) and browser sound-pack
builder (`cmd/packsound`) are included in the same Go module for local or
self-hosted SSH play (guest by default, with optional Save Code player profiles
and public High Scores API when `MR_PROFILE_DB` is configured). The desktop
client starts strictly local with zero network calls, offers optional opt-in
Save Code sync under **Profile** (pass `--offline` or `MR_OFFLINE=1` to disable
all online features), and never imports SSH or SQLite dependencies. See
[`terminal-ui/docs/SSH.md`](terminal-ui/docs/SSH.md) and
[`terminal-ui/docs/TESTING.md`](terminal-ui/docs/TESTING.md).

## This repository

| Path | What it is |
|---|---|
| `terminal-ui/` | The game — Go source, `Makefile`, `VERSION`, `LICENSE`, `THIRD-PARTY-NOTICES.txt` |
| `terminal-ui/cmd/` | `mrssh` (optional Wish SSH server) and `packsound` (SSH browser sound-pack builder) |
| `terminal-ui/internal/` | Poker rules, Royal Score, SFW/Check-in, rendering, saves, gallery, profiles, SSH server |
| `terminal-ui/assets/` | Prebuilt embedded artwork packs (`art.pack`, `poses.pack`, `checkin.pack`) and audio tracks |
| `terminal-ui/docs/` | SSH self-hosting (`SSH.md`) and build/testing (`TESTING.md`) documentation |
| `docs/readme/` | The screenshots and artwork shown on this page |

The private artwork production pipeline, source illustrations, balance
simulator, and release automation belong to the development tree and are not
published here; this repository ships everything needed to build, test, and run
both the desktop game and the SSH server standalone.

## Licence

MIT — see [LICENSE](LICENSE). That covers the game, its source code, its
artwork, its music and sound effects.

Bundled fonts and libraries keep their own licences, which are compatible with
the MIT licence; nothing here relicenses them. See
[`terminal-ui/THIRD-PARTY-NOTICES.txt`](terminal-ui/THIRD-PARTY-NOTICES.txt).

---

<p align="center">
  <a href="https://0xnorin.app/">0xNorin</a>
</p>
