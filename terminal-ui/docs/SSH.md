# Midnight Royale over SSH (Wish)

Midnight Royale ships a single-codebase SSH server binary (`cmd/mrssh`) built
from the exact same Go module, game engine, UI, artwork (`assets/art.pack`),
and `VERSION` as the offline desktop client (`midnight-royale`).

There is **no** separate guest/demo edition, **no** accounts, **no** SSO, and
**no** paywall. Every SSH player gets the complete current game: all 36
opponents across all 3 collections and all 180 scenes.

## Dependency separation

- The offline-first desktop binary (`bin/midnight-royale`) has **zero** Wish,
  SSH, or SQLite (`modernc.org/sqlite`) dependencies and makes zero network
  calls unless the player explicitly opts into online Profile sync (`P` /
  `--profile <id>`) or opens Online High Scores (`H`).
- The SSH server binary (`bin/mrssh`) has **zero** local audio device
  dependencies (`internal/audio`, `oto`, `oggvorbis`, `purego`) and **zero**
  embedded Ogg files (`assets/sound`). Both binaries are compiled statically
  with `CGO_ENABLED=0`.

`make parity` enforces both dependency boundaries, clean-room builds, identical
`--build-info` metadata (`version`, `commit`, `art_pack_sha256`), and identical
gameplay/rendered frames/gallery progression across desktop and SSH.

## Build and run locally

All commands run from `terminal-ui/`:

```bash
# Build desktop and SSH server binaries
make build-all

# Start local SSH server (loopback only, sound off by default)
make ssh-local

# Or start with optional browser audio
make ssh-local-audio
```

Defaults:
- SSH listen address: `127.0.0.1:22222` (`SSH_LISTEN`)
- Ed25519 host key: `.mrssh/id_ed25519` (`SSH_HOST_KEY`, auto-created with `0700`/`0600` permissions unless `-require-host-key` is passed)
- Optional audio bridge (only with `make ssh-local-audio` or `-audio-listen`): `127.0.0.1:22223` (`SSH_AUDIO_LISTEN`)

### Connect

From Linux, macOS, or WSL:

```bash
ssh -p 22222 127.0.0.1
```

From Windows Terminal / PowerShell (when `mrssh` runs in WSL2):

```powershell
ssh -p 22222 127.0.0.1
```

No SSH key or password is required (both anonymous and public-key SSH clients
work out of the box). Press `Ctrl+C` in the server terminal to stop `mrssh`
gracefully.

### Useful flags

| Flag | Default | Purpose |
|---|---|---|
| `-listen` | `127.0.0.1:22222` | TCP address to bind |
| `-host-key` | `.mrssh/id_ed25519` | Ed25519 host key path |
| `-require-host-key` | `false` | Refuse startup if host key does not exist |
| `-max-sessions` | `32` | Maximum simultaneous active SSH sessions |
| `-idle-timeout` | `15m` | Per-session idle timeout |
| `-max-timeout` | `4h` | Absolute session duration cap |
| `-colors` | `truecolor` | Color profile (`truecolor`, `256`, `16`) |
| `-renderer` | `direct` | Terminal renderer (`direct` pure-Go ANSI with DECSTBM scroll & backpressure, or `legacy` Bubble Tea) |
| `-ascii` | `false` | ASCII UI symbols and card suits (artwork stays Unicode) |
| `-reduced-motion` | `false` | Immediate drawer reveal |
| `-direct` | `false` | Skip the SSH lobby menu and enter Midnight Royale directly |
| `-audio-listen` | `""` | Optional loopback HTTP/SSE audio bridge address |
| `-profile-api-listen` | `""` | Optional loopback HTTP address for desktop profile sync & read-only High Scores (`MR_PROFILE_API_LISTEN`, e.g. `127.0.0.1:22224`) |
| `-highscore-cors-origin` | `""` | Optional `Access-Control-Allow-Origin` for `GET /api/highscores` (`MR_HIGHSCORE_CORS_ORIGIN`, default `https://0xnorin.app`) |
| `-audio-public-url` | `""` | Optional public HTTPS URL shown to SSH players behind a proxy |
| `-sound-pack-dir` | `bin/sound-pack` | Verified sound pack directory built by `make sound-pack` |
| `-build-info` | `false` | Print JSON build identity (`version`, `commit`, `art_pack_sha256`) |
| `-validate-assets` | `false` | Verify all 180 scenes, 36 faces, 3 collections, and intro |
| `-healthcheck` | `false` | Dial `-listen` and exit `0` when reachable |
| `-init-profile-db` | `false` | Explicitly initialize/migrate the SQLite profile DB at `MR_PROFILE_DB` and exit |
| `-backup-profile-db` | `""` | Write a verified SQLite online backup of `MR_PROFILE_DB` to this path and exit |
| `-replay-profile-deletions` | `false` | Replay `MR_PROFILE_DELETION_LOG` and inactivity expiry onto `MR_PROFILE_DB` and verify integrity |
| `-purge-expired-profiles` | `false` | Run one bounded inactivity expiry sweep against `MR_PROFILE_DB` (`-purge-dry-run=true` by default) |

## Optional player profiles (Profile ID)

Player profiles are **disabled by default**. Leaving `MR_PROFILE_DB` unset
preserves the original purely ephemeral SSH experience with zero disk writes.

When `MR_PROFILE_DB` is set to an initialized SQLite database path:

- **Anonymous guest play stays default:** every player starts as **Guest** with
  zero login walls, cookies, or IP identities. Guest progress stays strictly in
  connection memory (capped at 1,000 wins per session with a warning before the
  cap) and vanishes on disconnect with zero database rows created.
- **One 16-character Profile ID (`P`):** a centered `[ P Profile · Guest ]`
  control appears on row 0 of Collection Selection and Character Selection.
  Enter a Nickname (1–8 ASCII `A-Z0-9_-`) to mint a 16-character lowercase
  Crockford Base32 **Profile ID** (80 random bits from `crypto/rand`, e.g.
  `k7m94x2p8q3r5v6w`). High scores default to **Public** when a Nickname is set
  and can be toggled directly between **Public** and **Private** inside Profile.
- **Direct SSH auto-login:** connect with `ssh <profile-id>@play.0xnorin.app`
  to attach your profile automatically on arrival — the SSH lobby greets you
  with `Welcome back, <NICK>` and your progress summary. Any ordinary SSH
  username (or none at all) enters Guest mode silently.
- **Switch or paste full SSH command:** under **Profile → Switch Profile**,
  players can paste either a bare 16-character Profile ID or a full
  `ssh <profile-id>@play.0xnorin.app` command. The Profile summary masks the ID
  by default (`ssh ••••@play.0xnorin.app`) with one-click **Copy SSH**,
  **Show ID**, **High scores: Public/Private**, **Nickname**, and
  **Switch Profile** controls.
- **What saves and what does not:** completed runs (including replays and `0`
  scores) and earned Gallery images 2–5 are persisted atomically as soon as the
  hand settles (before pressing Continue). New attempts always start at image 1;
  active hands, cards, and chip stacks never resume across disconnects. Display
  settings, audio pairing, and the 18+ confirmation remain per-connection.
- **Profile ID storage:** the server stores only a domain-separated SHA-256
  digest (`mr-save-v1/`), never the plaintext ID in SQLite. Keep your Profile
  ID handy — anyone with it can play on your profile, and the server cannot
  recover a lost ID.
- **Inactivity expiry:** saved profiles and their history expire after **365
  days** of inactivity (configurable via `MR_PROFILE_RETENTION_DAYS`). Returning
  with your Profile ID or earning durable progress renews the window.
- **Fail-closed availability:** if `MR_PROFILE_DB` is configured but missing,
  uninitialized, or uses an unsupported newer schema version, `mrssh` alerts in
  the log and stays up in guest-only mode (`Saves unavailable · Guest only`)
  rather than silently creating a second empty database.
- **Host verification:** publish your server's verified Ed25519 SSH host key
  fingerprint alongside connection instructions (`ssh-keygen -lf /etc/midnight-royale/host_ed25519.pub`)
  so players can verify the server before entering a Profile ID.
- **Optional desktop Profile sync & High Scores API:** when `-profile-api-listen`
  (or `MR_PROFILE_API_LISTEN`) is set alongside `MR_PROFILE_DB`, `mrssh` also
  serves a loopback HTTP API on that address:
  - **Desktop sync (`/api/profile/*`, `Authorization: Bearer <ProfileID>`):**
    the installed `midnight-royale` desktop client starts strictly locally with
    zero network calls and never creates a profile or queues uploads without
    explicit opt-in under **Profile** (`P`, or passing `--profile <id>` at
    launch). Once connected, the 16-character Profile ID is saved locally
    (`profile.code`, `0600`) with auto-sync enabled (`profile.sync.json`,
    `0600`), and players can switch profiles or turn off sync cleanly. Pass
    `--offline` (or `MR_OFFLINE=1`) to block all online features, or
    `--profile-url` (`MR_PROFILE_URL`) to point at a local/staging server.
  - **Public read-only High Scores (`GET /api/highscores`, `GET /api/highscores/{collection}`, `GET /highscores`):**
    **SSH Verified only** — returns only profiles with **High scores: Public**
    (the default when setting a Nickname) that completed an entire collection
    over Wish SSH (`runs.source = 'ssh'`; `nickname` or `PLAYER`, total score,
    rank — never Profile IDs, digests, internal IDs, gallery unlocks, or
    private/desktop-only runs). Server-side 90-second run pacing guards against
    rapid automated score updates while preserving idempotent retries. Opening
    **H: Online High Scores** on desktop is a manual read-only fetch that never
    creates a profile or enables sync (and is disabled under `--offline` /
    `MR_OFFLINE=1`). `GET /highscores` renders a self-contained retro C64 /
    1980s arcade Hall of Fame page backed by the same cached JSON endpoint.

## Security and session boundaries

- **No passwords or accounts:** `PasswordHandler` and `KeyboardInteractiveHandler`
  are nil.
- **No shell, command execution, SFTP, or port forwarding:** non-PTY sessions,
  exec commands (`ssh host id`), SFTP subsystems, and local/reverse port
  forwarding are all rejected before any game model or frame buffer is allocated.
- **Clamped viewport and bounded concurrency:** terminal dimensions are clamped
  to `240 × 100` before Bubble Tea allocates buffers; active sessions are capped
  by `-max-sessions` and per-IP connection rate limiting.
- **TrueColor preserved without `COLORTERM`:** `mrssh` appends its explicit
  `tea.WithColorProfile` and composed message filter *after* Wish's
  `bubbletea.MakeOptions(sess)` so clients that omit `COLORTERM` are never
  silently quantized to 256 colors.
- **Ephemeral in-memory state:** each connection gets its own isolated
  `*ui.Model` (`DisableSave: true`), sharing only immutable decoded artwork.
  Every new connection sees the standard 18+ gate, and nothing is written to the
  server's filesystem.
- **SSH wire efficiency & living scenes:** `golang.org/x/crypto/ssh` (used by
  Wish) negotiates `compression: none`, so raw ANSI wire efficiency maps 1:1 to
  TCP bytes sent over SSH. The default `direct` renderer encodes `[]cell.Cell`
  diffs directly with zero steady-state allocations, `BSU/ESU` synchronized
  updates, `TCP_NODELAY`, hardware `DECSTBM` portrait scrolling (~88% smaller
  scroll frames), and automatic backpressure step-down (`NORMAL` ~3.9 kB/s at
  6 Hz → `SPARSAM` ~0.7 kB/s at 3 Hz → `OFF` 0 B/s).

## Optional local audio over SSH

Plain `ssh` always works muted with zero extra installation. When `mrssh` is
started with `make ssh-local-audio` (`-audio-listen 127.0.0.1:22223`), option
**2. Optional local audio** offers zero-install **Browser audio**:

- Open the clickable link shown in SSH (`http://127.0.0.1:22223/#pair=XXXX-XXXX`)
  and click **Enable Audio**.
- The `#pair=` fragment is never sent over HTTP and is cleared from the address
  bar immediately.
- The 29-track SHA-256-verified base sound pack (~1.5 MB: intro theme, 10
  table/UI sound effects, and 18 subtle giggle cues) caches in the browser once
  (`0 B` on subsequent sessions). When built with `AMBIENCE_DIR=<path> make sound-pack`
  (`cmd/packsound -ambience-dir`), up to 15 optional `.opus` background ambience
  loops are also included in the manifest and fetched lazily per scene with
  1.5 s Web Audio crossfades (cached forever by SHA-256).
- The audio bridge sends only allowlisted sound IDs (`internal/sfx`) and
  playback commands (`play`, `stop`, `music_play`, `music_fade`, `music_stop`,
  `ambience_play`, `ambience_stop`, `mute`, `sync`, `revoke`) — never cards,
  game state, or audio PCM streams. Pairing auto-enables sound (and starts any
  active scene ambience) in the SSH session immediately and revokes on SSH
  disconnect.
- If you prefer offline audio without keeping a browser tab open, install the
  native desktop binary (`midnight-royale`), which embeds all 29 base tracks
  plus all 15 seamless scene ambience loops.

### Self-hosting over the public internet

The local targets (`make ssh-local` and `make ssh-local-audio`) bind to loopback
only. Before exposing `mrssh` or the audio bridge publicly:

1. Terminate TLS (HTTPS/WSS) in front of the audio bridge with a real domain,
   strict `Origin`/`CORS` checks, and `Secure` cookies (`page.html` uses
   `crypto.subtle` and Cache API, which browsers restrict to `localhost` or
   HTTPS).
2. Store a persistent Ed25519 host key outside the repo (`-require-host-key`)
   and publish its fingerprint.
3. Add edge firewall/DDoS protection, reverse-proxy `X-Forwarded-For` handling
   (if behind a proxy), structured metrics/logging, and a Safari-compatible
   codec fallback (e.g., Opus/M4A) if public Safari browser audio is desired.
