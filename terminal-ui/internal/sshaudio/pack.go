// Package sshaudio provides an optional, loopback/HTTP local-audio bridge and
// reproducible SHA-256 verified sound pack for Midnight Royale SSH sessions.
//
// Plain SSH sessions always work with sound off and zero extra installation.
// When enabled, each SSH session receives a short-lived one-time pairing code
// that binds at most one local receiver (browser Web Audio page or small local
// helper client) to that session. Only predefined sound IDs from internal/sfx
// and playback commands are ever transmitted — never game state, cards, or
// audio PCM streams over SSH.
package sshaudio

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"midnight-royale/internal/sfx"
)

// TrackEntry describes one verified file inside a versioned sound pack.
type TrackEntry struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Codec    string `json:"codec"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256"`
	Category string `json:"category"` // "sfx" or "music"
}

// Manifest is the versioned, content-addressed inventory of a sound pack.
type Manifest struct {
	SchemaVersion      int          `json:"schema_version"`
	Version            string       `json:"version"`
	PackHash           string       `json:"pack_hash"`
	CodecSummary       string       `json:"codec_summary"`
	TotalSFXBytes      int64        `json:"total_sfx_bytes"`
	TotalMusicBytes    int64        `json:"total_music_bytes"`
	TotalAmbienceBytes int64        `json:"total_ambience_bytes,omitempty"`
	TotalBytes         int64        `json:"total_bytes"`
	SFX                []TrackEntry `json:"sfx"`
	Music              []TrackEntry `json:"music"`
	Ambience           []TrackEntry `json:"ambience,omitempty"`
}

// AllowedID reports whether id is a valid predefined sound or music identifier.
func AllowedID(id string) bool {
	return id == sfx.Music || slices.Contains(sfx.Names, id)
}

// AllowedAmbienceID reports whether id is a valid predefined Opus ambience loop.
func AllowedAmbienceID(id string) bool {
	return slices.Contains(sfx.AmbienceNames, id)
}

func sha256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// BuildSoundPack creates a reproducible sound pack directory from srcDir (e.g.
// assets/sound) into outDir atomically.
func BuildSoundPack(srcDir, outDir, version string) (Manifest, error) {
	return BuildSoundPackWithAmbience(srcDir, "", outDir, version)
}

// BuildSoundPackWithAmbience creates a reproducible SHA-256 verified sound pack
// from srcDir (.ogg SFX/Music) and optional ambienceDir (.opus seamless loops).
func BuildSoundPackWithAmbience(srcDir, ambienceDir, outDir, version string) (Manifest, error) {
	if version == "" {
		version = "dev"
	}
	parent := filepath.Dir(filepath.Clean(outDir))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("sound pack mkdir parent: %w", err)
	}
	stage, err := os.MkdirTemp(parent, ".sound-pack-stage-*")
	if err != nil {
		return Manifest{}, fmt.Errorf("sound pack stage dir: %w", err)
	}
	cleanupStage := true
	defer func() {
		if cleanupStage {
			_ = os.RemoveAll(stage)
		}
	}()

	m := Manifest{
		SchemaVersion: 1,
		Version:       version,
		CodecSummary:  "Ogg Vorbis",
	}
	packHash := sha256.New()
	_, _ = io.WriteString(packHash, version+"\n")

	copyTrack := func(id, category string) (TrackEntry, error) {
		filename := id + ".ogg"
		srcPath := filepath.Join(srcDir, filename)
		data, err := os.ReadFile(srcPath)
		if err != nil {
			return TrackEntry{}, fmt.Errorf("read %s: %w", filename, err)
		}
		sum := sha256.Sum256(data)
		hexSum := hex.EncodeToString(sum[:])
		dstPath := filepath.Join(stage, filename)
		if err := os.WriteFile(dstPath, data, 0o644); err != nil {
			return TrackEntry{}, fmt.Errorf("write %s: %w", filename, err)
		}
		_, _ = io.WriteString(packHash, fmt.Sprintf("%s:%s:%d:%s\n", category, id, len(data), hexSum))
		return TrackEntry{
			ID:       id,
			Filename: filename,
			Codec:    "audio/ogg; codecs=vorbis",
			Bytes:    int64(len(data)),
			SHA256:   hexSum,
			Category: category,
		}, nil
	}

	for _, id := range sfx.Names {
		entry, err := copyTrack(id, "sfx")
		if err != nil {
			return Manifest{}, err
		}
		m.SFX = append(m.SFX, entry)
		m.TotalSFXBytes += entry.Bytes
	}
	musicEntry, err := copyTrack(sfx.Music, "music")
	if err != nil {
		return Manifest{}, err
	}
	m.Music = append(m.Music, musicEntry)
	m.TotalMusicBytes += musicEntry.Bytes
	m.TotalBytes = m.TotalSFXBytes + m.TotalMusicBytes

	if ambienceDir != "" {
		for _, id := range sfx.AmbienceNames {
			filename := id + ".opus"
			srcPath := filepath.Join(ambienceDir, filename)
			data, err := os.ReadFile(srcPath)
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return Manifest{}, fmt.Errorf("read ambience %s: %w", filename, err)
			}
			sum := sha256.Sum256(data)
			hexSum := hex.EncodeToString(sum[:])
			if err := os.WriteFile(filepath.Join(stage, filename), data, 0o644); err != nil {
				return Manifest{}, fmt.Errorf("write ambience %s: %w", filename, err)
			}
			_, _ = io.WriteString(packHash, fmt.Sprintf("ambience:%s:%d:%s\n", id, len(data), hexSum))
			m.Ambience = append(m.Ambience, TrackEntry{
				ID:       id,
				Filename: filename,
				Codec:    "audio/ogg; codecs=opus",
				Bytes:    int64(len(data)),
				SHA256:   hexSum,
				Category: "ambience",
			})
			m.TotalAmbienceBytes += int64(len(data))
		}
		if len(m.Ambience) > 0 {
			m.CodecSummary = "Ogg Vorbis + Opus Ambience"
		}
	}
	m.PackHash = hex.EncodeToString(packHash.Sum(nil))

	manifestBytes, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), manifestBytes, 0o644); err != nil {
		return Manifest{}, fmt.Errorf("write manifest: %w", err)
	}

	// Self-verify staged pack before touching outDir.
	if _, err := VerifySoundPack(stage); err != nil {
		return Manifest{}, fmt.Errorf("staged pack verification failed: %w", err)
	}

	// Atomic swap with rollback if rename fails, preserving any previous working pack.
	backup := outDir + ".prev"
	_ = os.RemoveAll(backup)
	hadOld := false
	if _, err := os.Stat(outDir); err == nil {
		if err := os.Rename(outDir, backup); err != nil {
			return Manifest{}, fmt.Errorf("backup existing pack: %w", err)
		}
		hadOld = true
	}
	if err := os.Rename(stage, outDir); err != nil {
		if hadOld {
			_ = os.Rename(backup, outDir)
		}
		return Manifest{}, fmt.Errorf("activate new sound pack: %w", err)
	}
	cleanupStage = false
	if hadOld {
		_ = os.RemoveAll(backup)
	}
	return m, nil
}

// VerifySoundPack loads manifest.json from dir and verifies every referenced
// file exists inside dir (no path traversal), has an allowlisted ID, exact byte
// size, and exact SHA-256 digest.
func VerifySoundPack(dir string) (Manifest, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return Manifest{}, fmt.Errorf("sound pack manifest: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse manifest: %w", err)
	}
	if m.SchemaVersion != 1 {
		return Manifest{}, fmt.Errorf("unsupported manifest schema %d", m.SchemaVersion)
	}
	all := make([]TrackEntry, 0, len(m.SFX)+len(m.Music))
	all = append(all, m.SFX...)
	all = append(all, m.Music...)
	if len(all) == 0 {
		return Manifest{}, errors.New("sound pack manifest has no tracks")
	}
	seen := map[string]bool{}
	for _, tr := range all {
		if !AllowedID(tr.ID) {
			return Manifest{}, fmt.Errorf("unknown track id %q", tr.ID)
		}
		if seen[tr.ID] {
			return Manifest{}, fmt.Errorf("duplicate track id %q", tr.ID)
		}
		seen[tr.ID] = true
		if tr.Filename == "" || strings.Contains(tr.Filename, "/") || strings.Contains(tr.Filename, "\\") || strings.Contains(tr.Filename, "..") {
			return Manifest{}, fmt.Errorf("unsafe track filename %q", tr.Filename)
		}
		gotSum, gotBytes, err := sha256File(filepath.Join(dir, tr.Filename))
		if err != nil {
			return Manifest{}, fmt.Errorf("verify %s: %w", tr.Filename, err)
		}
		if gotBytes != tr.Bytes {
			return Manifest{}, fmt.Errorf("size mismatch for %s: got %d want %d", tr.Filename, gotBytes, tr.Bytes)
		}
		if gotSum != tr.SHA256 {
			return Manifest{}, fmt.Errorf("sha256 mismatch for %s: got %s want %s", tr.Filename, gotSum, tr.SHA256)
		}
	}
	for _, id := range append([]string{sfx.Music}, sfx.Names...) {
		if !seen[id] {
			return Manifest{}, fmt.Errorf("manifest missing required track %q", id)
		}
	}
	seenAmb := map[string]bool{}
	for _, tr := range m.Ambience {
		if !AllowedAmbienceID(tr.ID) {
			return Manifest{}, fmt.Errorf("unknown ambience id %q", tr.ID)
		}
		if seenAmb[tr.ID] {
			return Manifest{}, fmt.Errorf("duplicate ambience id %q", tr.ID)
		}
		seenAmb[tr.ID] = true
		if tr.Filename == "" || strings.Contains(tr.Filename, "/") || strings.Contains(tr.Filename, "\\") || strings.Contains(tr.Filename, "..") {
			return Manifest{}, fmt.Errorf("unsafe ambience filename %q", tr.Filename)
		}
		gotSum, gotBytes, err := sha256File(filepath.Join(dir, tr.Filename))
		if err != nil {
			return Manifest{}, fmt.Errorf("verify ambience %s: %w", tr.Filename, err)
		}
		if gotBytes != tr.Bytes {
			return Manifest{}, fmt.Errorf("size mismatch for ambience %s: got %d want %d", tr.Filename, gotBytes, tr.Bytes)
		}
		if gotSum != tr.SHA256 {
			return Manifest{}, fmt.Errorf("sha256 mismatch for ambience %s: got %s want %s", tr.Filename, gotSum, tr.SHA256)
		}
	}
	return m, nil
}
