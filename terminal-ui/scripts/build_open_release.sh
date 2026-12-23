#!/usr/bin/env bash
# Builds the Midnight Royale open-source release artifacts into
# dist/open/v<VERSION>/:
#   - 5 desktop zips:  midnight-royale-<ver>-<os>-<arch>.zip
#   - 5 SSH zips:      midnight-royale-ssh-<ver>-<os>-<arch>.zip (mrssh + sound-pack + SSH.md)
#   - 5 helper zips:   midnight-royale-mraudio-<ver>-<os>-<arch>.zip (mraudio)
#   - BUILD-INFO.txt and SHA256SUMS covering every zip archive.
set -euo pipefail
export PATH="$PATH:$HOME/.local/opt/go/bin:$HOME/go/bin:/usr/local/go/bin:$HOME/.local/bin"
cd "$(dirname "$0")/.."

VERSION="$(tr -d '\r\n' < VERSION)"
COMMIT="$(git -C .. rev-parse --short HEAD 2>/dev/null || echo unknown)"
FULL_COMMIT="$(git -C .. rev-parse HEAD 2>/dev/null || echo unknown)"
GO_VER="$(go version)"
BUILT="$(date -u +%Y%m%dT%H%M%SZ)"
OUT="dist/open/v${VERSION}"
rm -rf "$OUT"
mkdir -p "$OUT"

LDFLAGS="-s -w -X main.buildCommit=${COMMIT} -X main.buildTime=${BUILT} -X midnight-royale/internal/buildinfo.Version=${VERSION} -X midnight-royale/internal/buildinfo.Commit=${COMMIT} -X midnight-royale/internal/buildinfo.Built=${BUILT}"

targets="windows/amd64 linux/amd64 linux/arm64 darwin/amd64 darwin/arm64"

echo "=== Building verified sound pack v${VERSION} ==="
PACK_DIR="$OUT/sound-pack"
go run ./cmd/packsound -src assets/sound -out "$PACK_DIR" -version "$VERSION"

echo "=== Building desktop release archives (v${VERSION}) ==="
DESK_INFO=""
for target in $targets; do
  os="${target%/*}"
  arch="${target#*/}"
  name="${os}-${arch}"
  pkg="midnight-royale-${VERSION}-${name}"
  dir="$OUT/$pkg"
  mkdir -p "$dir"
  bin="midnight-royale"
  if [ "$os" = "windows" ]; then bin="midnight-royale.exe"; fi
  echo "building desktop $name"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
    -ldflags "$LDFLAGS" -o "$dir/$bin" .
  cp LICENSE README.md THIRD-PARTY-NOTICES.txt "$dir/"
  if [ "$os" = "windows" ]; then
    cp Start-Midnight-Royale.ps1 "$dir/"
  fi
  if [ "$os" = "linux" ] && [ "$arch" = "amd64" ]; then
    bash scripts/smoke_startup.sh "$dir/$bin"
    "$dir/$bin" --validate-assets >/dev/null
    DESK_INFO="$("$dir/$bin" --build-info)"
  fi
  ( cd "$OUT" && zip -qr "${pkg}.zip" "$pkg" )
  echo "  -> $OUT/${pkg}.zip"
done

echo "=== Building SSH server (mrssh + sound-pack) bundles (v${VERSION}) ==="
SSH_INFO=""
for target in $targets; do
  os="${target%/*}"
  arch="${target#*/}"
  name="${os}-${arch}"
  pkg="midnight-royale-ssh-${VERSION}-${name}"
  dir="$OUT/$pkg"
  mkdir -p "$dir"
  bin="mrssh"
  if [ "$os" = "windows" ]; then bin="mrssh.exe"; fi
  echo "building mrssh $name"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
    -ldflags "$LDFLAGS" -o "$dir/$bin" ./cmd/mrssh
  cp -R "$PACK_DIR" "$dir/sound-pack"
  cp docs/SSH.md "$dir/SSH.md"
  cp LICENSE THIRD-PARTY-NOTICES.txt "$dir/"
  if [ "$os" = "linux" ] && [ "$arch" = "amd64" ]; then
    "$dir/$bin" -validate-assets >/dev/null
    SSH_INFO="$("$dir/$bin" -build-info)"
  fi
  ( cd "$OUT" && zip -qr "${pkg}.zip" "$pkg" )
  echo "  -> $OUT/${pkg}.zip"
done

echo "=== Building SSH terminal audio helper (mraudio) bundles (v${VERSION}) ==="
for target in $targets; do
  os="${target%/*}"
  arch="${target#*/}"
  name="${os}-${arch}"
  pkg="midnight-royale-mraudio-${VERSION}-${name}"
  dir="$OUT/$pkg"
  mkdir -p "$dir"
  bin="mraudio"
  if [ "$os" = "windows" ]; then bin="mraudio.exe"; fi
  echo "building mraudio $name"
  GOOS="$os" GOARCH="$arch" CGO_ENABLED=0 go build -trimpath \
    -ldflags "$LDFLAGS" -o "$dir/$bin" ./cmd/mraudio
  cp LICENSE THIRD-PARTY-NOTICES.txt "$dir/"
  if [ "$os" = "linux" ] && [ "$arch" = "amd64" ]; then
    ver_out="$("$dir/$bin" -version)"
    case "$ver_out" in
      *"$VERSION"*) ;;
      *) echo "ERROR: mraudio -version mismatch: $ver_out" >&2; exit 1 ;;
    esac
  fi
  ( cd "$OUT" && zip -qr "${pkg}.zip" "$pkg" )
  echo "  -> $OUT/${pkg}.zip"
done

# Verify desktop and mrssh report identical version, commit, and art_pack_sha256.
python3 - "$DESK_INFO" "$SSH_INFO" "$VERSION" <<'PY'
import json, sys
desk = json.loads(sys.argv[1])
ssh = json.loads(sys.argv[2])
want = sys.argv[3]
for k in ("version", "commit", "art_pack_sha256"):
    if not desk.get(k) or desk.get(k) != ssh.get(k):
        raise SystemExit(f"build-info mismatch on {k}: desktop={desk.get(k)!r} ssh={ssh.get(k)!r}")
if desk["version"] != want:
    raise SystemExit(f"version mismatch: got {desk['version']!r}, want {want!r}")
print(f"build-info parity verified: version={desk['version']} commit={desk['commit']} art={desk['art_pack_sha256'][:12]}")
PY

{
  echo "Midnight Royale ${VERSION} Release Build Info"
  echo "Version:       ${VERSION}"
  echo "Commit:        ${COMMIT}"
  echo "Source Commit: ${FULL_COMMIT}"
  echo "Go Version:    ${GO_VER}"
  echo "Built:         ${BUILT}"
  if [ -n "${GITHUB_REPOSITORY:-}" ]; then
    echo "Source Repo:   https://github.com/${GITHUB_REPOSITORY}"
  fi
  if [ -n "${GITHUB_RUN_ID:-}" ] && [ -n "${GITHUB_REPOSITORY:-}" ]; then
    echo "Workflow Run:  https://github.com/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}"
  fi
  echo ""
  echo "Desktop --build-info (linux/amd64):"
  echo "$DESK_INFO"
  echo ""
  echo "SSH Server -build-info (linux/amd64):"
  echo "$SSH_INFO"
} > "$OUT/BUILD-INFO.txt"

( cd "$OUT" && LC_ALL=C sha256sum *.zip > SHA256SUMS )
echo
echo "artifacts in $OUT:"
ls -lh "$OUT"/*.zip
echo
echo "sha256:"
cat "$OUT/SHA256SUMS"
