# Midnight Royale 2.3.1

A heads-up five-card draw poker game for the terminal. Free, open source under
the MIT license, playable offline or with automatic Save Code sync across SSH
and desktop.

## The free edition

Every collection is included in the game itself: all **36 characters** across
**Grand Riviera Hotel**, **Azure Palms Resort** and **Starlight Lodge**. Everything
is included: start the game and the complete roster is playable.

Progress, personal bests and preferences are saved locally on your machine and
automatically synced in the background via a private Save Code (pass
`--offline` or `MR_OFFLINE=1` to stay strictly local).

## Requirements

A TrueColor terminal of at least 100 x 35 cells. 104 x 40 or larger is
recommended.

## Run

- **Windows:** run `Start-Midnight-Royale.ps1`, or launch `midnight-royale.exe`.
  The game needs a terminal of at least **100 x 35** cells; a smaller window shows a
  resize hint instead of the table, and `Start-Midnight-Royale.ps1` grows the console
  for you when Windows allows it.
- **Linux / macOS:** run `./midnight-royale`.

## Build from source

```bash
go build -o midnight-royale .
./midnight-royale --validate-assets   # verifies 180 scenes / 36 characters
```

## Optional SSH server (same codebase)

An optional Wish SSH server (`cmd/mrssh`) builds from the exact same codebase
and serves the full game over SSH (ephemeral guest sessions by default, with
optional private Save Code player profiles when `MR_PROFILE_DB` is configured;
muted by default, with optional local audio via **Browser** or **`mraudio`**):

```bash
make build-all
make ssh-local         # connect via: ssh -p 22222 127.0.0.1
make ssh-local-audio   # adds optional audio (Browser or bin/mraudio) on http://127.0.0.1:22223/
```

See `docs/SSH.md` and `docs/TESTING.md` for details.

## Play

Pick a character and beat your opponents across five levels to win. Press
`F1` (or `?`) at any time for the full in-game control and rules reference.

## License

MIT. See `LICENSE` and `THIRD-PARTY-NOTICES.txt`.

## Version history

See `docs/V2.1-FREE-EDITION.md` for what changed in 2.1.0.
