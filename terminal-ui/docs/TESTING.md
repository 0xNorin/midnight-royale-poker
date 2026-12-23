# Testing

Everything runs from `terminal-ui/` and needs Go; the performance check also
needs Python 3 and Linux (WSL works).

```bash
make check     # everything below that can fail; run it before every push
```

| Command | What it answers |
|---|---|
| `make lint` | Is the code formatted, and does `go vet` accept it? |
| `make test` | Do the rules, screens, artwork, sound, SSH server, audio bridge and saves still work? |
| `make portable` | Does the artwork unpack to the same pixels on ARM processors? |
| `make smoke` | Does the real binary start, and is all its artwork intact? |
| `make perf` | Are size, start time (first output, complete title, interactive) and memory within budget? |
| `make wire` | How many bytes does each step send to the terminal? |
| `make bench` | How long does each screen take to draw? |
| `make cross` | Does it build for every platform we release? |
| `make build-all` | Build both offline desktop (`bin/midnight-royale`) and Wish SSH (`bin/mrssh`) |
| `make parity` | Clean-room build + `--build-info` + dep isolation + 36 opponents / 180 scenes + seeded desktop-vs-SSH parity |
| `make ssh-test` | SSH server Go tests + live OpenSSH/tmux/`pyte` verification and compression measurement |
| `make ssh-load` | 1/8/32-session SSH load, RTT 0–200 ms, leak checks, over-capacity, slow reader, reconnects |
| `make audio-test` | Reproducible sound pack, SHA-256 cache reuse (0 B on 2nd conn), pairing security, `page.html` JS, live SSH SSE |
| `make conpty` | Native Windows 11 ConPTY verification across TrueColor, 256-color and 16+ASCII profiles |
| `make repeat` | Repeat uncached high-risk suites `RUNS=100 SEED=4242` with replayable failure bundles |
| `make replay` | Replay a saved failure artifact bundle (`CASE=test-artifacts/<case>`) |
| `make verify-all` | Run all available verification environments and print a PASS / FAIL / NOT RUN matrix |

## Nothing changed by accident

`internal/ui/golden_test.go` draws every screen in several sizes and compares
each cell and colour with `testdata/golden.txt`. It also compares every picture
with `testdata/artwork.txt`. A failure writes the new frame to
`/tmp/midnight-golden/`; show it with `cat`.

If the change is intended, run `make golden` and read the diff before
committing it.

## It is still fast

Budgets live next to the measurements:

- `scripts/perf.py`: binary size, compressed size, time to the first frame,
  memory at the title screen.
- `TestWireBudget` in `internal/ui/wire_test.go`: bytes per step. Over SSH this
  is what the player waits for.

Lower a budget after an improvement. Raise one only for something the player
can see or hear. To compare with an earlier build:

```bash
make perf OLD=dist/open/v2.1.1/midnight-royale-2.1.1-linux-amd64/midnight-royale
```

| | 2.1.1 | base `e80cbbc` | now |
|---|---|---|---|
| Binary | 56.4 MB | 13.56 MB | 12.13 MB |
| Compressed (`zlib -9`) | 15.7 MB | 9.72 MB | 8.28 MB |
| First frame (2 kB / title) | 769 ms | 23.9 ms | 22.8 ms |
| Interactive ready | 784 ms | 39.0 ms | 38.2 ms |
| Memory at the title | 332 MB | 19.0 MB | 16.1 MB |
| `BenchmarkView/game` | — | 160.3 µs / 271.6 kB / 756 allocs | 54.5 µs / 95.1 kB / 20 allocs |
| `BenchmarkDecodeScene` | — | 14.82 ms / 795.7 kB / 10 allocs | 13.87 ms / 49.2 kB / 1 alloc |
| Scroll one row | 132 kB | 3.6 kB | 3.6 kB |

Times are from one development machine (Core Ultra 9 285H, WSL2 Linux 6.6, Go 1.27.1); compare on the same one.
Desktop binary reduction (-1.43 MB) comes primarily from shortening `intro-music.ogg` to 60 s + 8 s smooth fade-out (from 180 s, preserving 96 kbps 44.1 kHz Vorbis quality). Frame rendering CPU (~3× faster) and per-frame allocations (-97.4% on `game`) come from fast SGR/decimal encoding, canvas pooling, zero-allocation character lookup, and direct cell drawing.

## The terminal shows what we drew

`internal/ui/wire_test.go` plays the game against a small terminal emulator and
compares its screen with the frame after every key. It catches errors in moving
rows instead of repainting them. The emulator stops at any control sequence it
does not know, so a new version of the terminal library may need one added.

## Artwork

`make art` rebuilds `assets/art.pack` from `../players/terminal-artwork` and
verifies every pixel. Changing `internal/art/codec.go` can make the pack
unreadable, so rebuild it and run `make portable` afterwards.

## Sound

Tests never play anything. `MR_AUDIO_SMOKE=1 go test ./internal/audio` does.

## What still needs a person

Fonts, true colour, mouse feel and sound in Windows Terminal. For problems a
player reports, run with `--debug-log` and read `app.log` in the data folder
(`%LOCALAPPDATA%\MidnightRoyale\logs` on Windows).

## Extended checks

Keep the usual `make check` on each push. Use the following from Linux or WSL
for renderer, input, dependency or save changes. The deep checks require
tmux (tested with 3.4), a UTF-8 locale and a working Go race toolchain.

| Command | Coverage |
|---|---|
| `make deep` | PTY, exhaustive rules, dimension sweeps, concurrent models, race and fuzz |
| `make terminal` | Start the built binary on a private tmux socket with an empty home and no PulseAudio server |
| `make captures` | Same run plus ANSI and PNG files in ignored bin/captures (requires Pillow and DejaVu Sans Mono) |
| `make mutations` | Inject a wrong wheel, extra chip, shifted portrait and unsafe save via temporary Go overlays. Require the specific test to fail |
| `make race` | All packages including the live UI tests |
| `make fuzz FUZZTIME=1m` | Exercise artwork, saves and UI events for one minute each. Default 15s per target |
| `make soak DURATION=10m` | Render 32 independent models concurrently. Default two minutes. Stop if retained heap exceeds the warm sample by 8 MiB |

The fast suite runs 512 deterministic matches, checks every action for chip
conservation and drives the user controls through seeded wins, losses and ties.
The opponent acts synchronously in these routes. Short-stack tests also cover
refunds, a clicked all-in and duplicate messages. Save tests inject ENOSPC
after a partial temporary write and leave a simulated crashed writer's file
beside a valid save. They never fill a real disk.

The deep run compares all 2,598,960 hands with a second evaluator including
every kicker, checks the category histogram and plays 20,000 matches. It
checks row widths and hit bounds across every width 100–180 and height 35–80
on nine screens with both symbol settings. Separately, it compares all 180
portraits against decoded source rows at five sizes and three scroll positions.
The shorter concurrency check in this run renders 48,000 frames. Idle heap
per model excludes shared art, terminal buffers and any transport.

The tmux check compares styled captures after scrolling, closing a pause
overlay, resizing through 80×24 and restoring the cards. The PNG helper uses
a fixed font and reference palette for these captures. Font metrics, display
scaling and colours may differ on a player's terminal. Inspect the RGB images
first. For smaller transfers try `--colors=256` or `--colors=16`. Truecolor
remains the default. The 16-colour test also uses `--ascii`, which simplifies
marks and suits while keeping Unicode artwork. The printed zlib result is
a compression estimate for the collection transition only.

### Manual release pass

- On Windows Terminal and macOS check seams between half blocks, card suits,
  scroll direction, window resizing, mouse targets and double clicks.
- Listen for clicks, volume changes, fades and mute during a sound.
- Check startup and animated transitions on a slow connection once an SSH
  transport exists. The PTY checks run locally.

### Local comparison against 25aaaea

WSL linux/amd64, Core Ultra 9 285H, 104×40, stripped binaries. The first
four rows use the same perf.py invocation (median of five starts, empty home,
no audio server). First output is the 2,000-byte threshold. BenchmarkView
uses 300 ms samples, one before and the median of three after. Small timing
differences may be noise.

| Metric | Release 2.1.1 | 25aaaea | Updated |
|---|---:|---:|---:|
| Binary, decimal MB | 56.374 | 13.112 | 13.562 |
| zlib -9, decimal MB | 15.719 | 9.520 | 9.721 |
| First output, ms | 772.9 | 26.6 | 25.1 |
| Title RSS, MiB | 331.5 | 20.3 | 19.7 |
| Opening, µs / view | — | 42.4 | 30.9 |
| Game, µs / view | — | 164.9 | 149.7 |
| Game, bytes allocated / view | — | 369,409 | 270,383 |
| Next opponent, bytes | — | 2,510 | 2,510 |
| Scroll one line, bytes | — | 3,638 | 3,638 |

Updating Bubble Tea plus its required ANSI version alone added 426 kB.
The complete change adds 451 kB. Frame scratch storage is pooled with a
512 KiB retention cap per buffer. The 397 reference frames remain unchanged.

The tmux collection transition measured 86,731 / 35,750 / 16,019 bytes for
RGB / 256 / 16 colours. The last includes ASCII controls. One-shot zlib on
those bytes produced 21,942 / 4,218 / 2,006 bytes. Windows pipe tests used
128,351 bytes for a line scroll because Bubble Tea disables scroll optimization
on Windows. Animated drawer close and open measured 63,050 and 31,623 bytes
on Linux. Timing can change how many intermediate frames are transmitted.

A local lossless comparison encoded the 180 decoded RGB scenes with Go
image/png at best compression and checked every pixel after decoding.
The scenes alone used 5,510,816 bytes against 4,582,174 for the entire
custom pack. PNG decoded in roughly 0.42 ms per scene against 16 ms for
the pack on this machine. Keep the pack for download size, and revisit PNG
if first access to an uncached scene becomes a bottleneck.
