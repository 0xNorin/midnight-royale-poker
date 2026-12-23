package art

import "testing"

func TestAssetControlsFailClosed(t *testing.T) {
	for _, s := range []string{"\x1b[2J▀", "\x1b]52;c;YXNk\x07▀", "▀\t▀", "\x1b[38;2;999;0;0m▀", "\x1b[38;2;10m▀", "\x1b[5m▀", "▀\r", "\xff"} {
		if _, err := Parse(s); err == nil {
			t.Fatalf("accepted hostile/invalid asset %q", s)
		}
	}
}
func TestNoRaggedRowsOrWrapping(t *testing.T) {
	if _, err := Parse("▀▀\n▀\n"); err == nil {
		t.Fatal("accepted inconsistent dimensions")
	}
}
