// Command packsound builds a reproducible, SHA-256 verified sound pack from
// assets/sound into a standalone output directory for optional SSH local audio.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"midnight-royale/internal/sshaudio"
)

func main() {
	src := flag.String("src", "assets/sound", "source directory containing .ogg files")
	ambienceDir := flag.String("ambience-dir", "", "optional directory containing .opus ambience loop files")
	out := flag.String("out", "bin/sound-pack", "destination directory for the versioned sound pack")
	version := flag.String("version", "", "pack version (defaults to VERSION file)")
	flag.Parse()

	ver := *version
	if ver == "" {
		if raw, err := os.ReadFile("VERSION"); err == nil {
			ver = strings.TrimSpace(string(raw))
		}
	}
	m, err := sshaudio.BuildSoundPackWithAmbience(*src, *ambienceDir, *out, ver)
	if err != nil {
		fmt.Fprintln(os.Stderr, "packsound:", err)
		os.Exit(1)
	}
	fmt.Printf("Built sound pack v%s in %s: %d SFX (%d B) + %d Music (%d B) + %d Ambience (%d B) = %d B initial (pack_hash=%s)\n",
		m.Version, *out, len(m.SFX), m.TotalSFXBytes, len(m.Music), m.TotalMusicBytes, len(m.Ambience), m.TotalAmbienceBytes, m.TotalBytes, m.PackHash[:12])
}
