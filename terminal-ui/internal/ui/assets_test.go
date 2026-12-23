package ui

import (
	"testing"

	"midnight-royale/assets"
)

// A damaged download must be refused before the terminal enters raw mode, or at
// the latest by --validate-assets, never shown.
func TestDamagedArtPackIsRefused(t *testing.T) {
	good := assets.Art
	for name, data := range map[string][]byte{
		"missing":         nil,
		"not a pack":      []byte("▀▀▀▀▀▀▀▀"),
		"truncated index": good[:200],
		"truncated data":  good[:len(good)-1000],
	} {
		if _, err := LoadAssets(data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	flipped := append([]byte(nil), good...)
	flipped[len(flipped)/2] ^= 0x10
	a, err := LoadAssets(flipped)
	if err != nil {
		t.Fatal(err)
	}
	if a.Validate() == nil {
		t.Error("a flipped bit went unnoticed")
	}
}
