// Package buildinfo reports the shared compile-time identity of both the
// offline desktop client and the Wish SSH server.
package buildinfo

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"runtime"
)

// Set with -ldflags -X from the shared Makefile build.
var (
	Version = ""
	Commit  = "unknown"
	Built   = "unknown"
)

// Info is the JSON structure printed by --build-info on both binaries.
type Info struct {
	Binary        string `json:"binary"`
	Version       string `json:"version"`
	Commit        string `json:"commit"`
	Built         string `json:"built"`
	OS            string `json:"os"`
	Arch          string `json:"arch"`
	ArtPackSHA256 string `json:"art_pack_sha256"`
}

// ArtPackSHA256 returns the lowercase hex SHA-256 digest of the embedded art pack.
func ArtPackSHA256(artPack []byte) string {
	sum := sha256.Sum256(artPack)
	return hex.EncodeToString(sum[:])
}

// WriteJSON encodes Info as pretty-printed JSON.
func WriteJSON(w io.Writer, binary, version, commit, built string, artPack []byte) error {
	if commit == "" {
		commit = Commit
	}
	if built == "" {
		built = Built
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(Info{
		Binary:        binary,
		Version:       version,
		Commit:        commit,
		Built:         built,
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		ArtPackSHA256: ArtPackSHA256(artPack),
	})
}
