package ui

import (
	"testing"

	"midnight-royale/assets"
)

// go test ./internal/ui -run '^$' -bench . -benchmem

func BenchmarkLoadAssets(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := LoadAssets(assets.Art); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkView(b *testing.B) {
	for _, screen := range []string{"opening", "collection", "select", "intro", "game", "settings"} {
		b.Run(screen, func(b *testing.B) {
			m := goldenModel(b, screen, 104, 40, nil)
			b.ReportAllocs()
			for b.Loop() {
				_ = m.View()
			}
		})
	}
}
