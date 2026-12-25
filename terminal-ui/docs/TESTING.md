# Building and Testing

All commands run from `terminal-ui/` and require Go 1.27 or newer. No external
artwork tools, Python environment, or network access is required once Go module
dependencies are cached.

## Quick verification

```bash
cd terminal-ui
make check
```

Or run the underlying Go commands directly:

```bash
cd terminal-ui
go vet ./...
go test -count=1 ./...
CGO_ENABLED=0 go build -trimpath -o bin/midnight-royale .
CGO_ENABLED=0 go build -trimpath -o bin/mrssh ./cmd/mrssh
./bin/midnight-royale --validate-assets
./bin/mrssh -validate-assets
```

## Available targets

| Command | What it verifies |
|---|---|
| `make check` | Runs `lint`, `test`, `portable`, and `validate` (`--validate-assets` on desktop and `mrssh`) |
| `make lint` | Checks `gofmt` cleanliness and runs `go vet ./...` |
| `make test` | Runs the complete Go test suite (`go test -count=1 ./...`) across poker rules, SFW/Check-in, offline/sync isolation, gallery, artwork, audio, SSH server, and UI |
| `make portable` | Re-runs artwork pack and golden tests under `GOAMD64=v3` (FMA-enabled floating point) |
| `make build` | Builds the static desktop client (`bin/midnight-royale`, `CGO_ENABLED=0`) |
| `make ssh-build` | Builds the static Wish SSH server (`bin/mrssh`, `CGO_ENABLED=0`) |
| `make build-all` | Builds both `bin/midnight-royale` and `bin/mrssh` |
| `make sound-pack` | Generates the SHA-256-verified browser sound pack for optional SSH audio (`bin/sound-pack`) via `cmd/packsound` |
| `make ssh-local` | Starts `mrssh` on `127.0.0.1:22222` (connect with `ssh -p 22222 127.0.0.1`) |
| `make ssh-local-audio` | Starts `mrssh` with the optional browser audio bridge on `http://127.0.0.1:22223/` |
| `make parity` | Verifies desktop and `mrssh` share identical `--build-info` metadata, enforces strict dependency isolation (no SSH/SQLite in desktop, no local audio/Ogg in `mrssh`), and runs the Go parity suite (`TestParity*`) |
| `make cross` | Cross-compiles both `midnight-royale` and `mrssh` for all five release targets (`windows/amd64`, `linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`) |
| `make wire` | Verifies terminal wire byte budgets per interaction step |
| `make bench` | Runs rendering and artwork decoding benchmarks |
| `make race` | Runs `go test -race ./...` (requires a working Go race toolchain / CGO) |

## Embedded artwork and sound

The prebuilt runtime artwork packs (`assets/art.pack`, `assets/poses.pack`,
`assets/checkin.pack`) and audio tracks (`assets/sound/*.ogg`) ship directly in
this repository so anyone can build, test, and verify both `midnight-royale`
and `mrssh` standalone without any private asset pipeline.

- `--validate-assets` verifies all 180 scenes, 36 character faces, 3
  collections, portrait animations, Check-in artwork, and intro assets.
- `internal/ui/golden_test.go` checks rendered screens and decoded artwork
  against `internal/ui/testdata/golden.txt` and `internal/ui/testdata/artwork.txt`.
- Unit tests never play real audio; audio streams are tested with synthetic
  decoders.

## Verifying a clean build

To verify that desktop and SSH builds match and that no unexpected dependencies
cross the binary boundary:

```bash
cd terminal-ui
make parity
make sound-pack
make cross
```

For SSH server configuration, optional Save Code player profiles, and browser
audio details, see [`docs/SSH.md`](SSH.md).
