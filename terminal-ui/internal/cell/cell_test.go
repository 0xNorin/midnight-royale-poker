package cell

import (
	"slices"
	"testing"
)

// What AppendANSI writes must decode to the same visible cells.
func TestRoundTrip(t *testing.T) {
	red, blue := RGB(255, 0, 0), RGB(0, 0, 255)
	row := []Cell{
		{'a', red, blue, 0},
		{'b', red, blue, Bold},
		{'▀', blue, red, 0},
		{' ', 0, red, 0},
		{'世', red, 0, Underline}, {0, red, 0, Underline},
		{'c', 0, 0, 0},
		{'d', 0, blue, Faint | Strike},
		{'✦', red, blue, 0},
	}
	back, err := Append(nil, string(AppendANSI(nil, row)))
	if err != nil {
		t.Fatal(err)
	}
	for i := range back {
		if back[i].Rune == ' ' {
			back[i].FG = 0
		}
	}
	if !slices.Equal(back, row) {
		t.Errorf("got  %v\nwant %v", back, row)
	}
}

func TestOutputIsMinimal(t *testing.T) {
	red, blue := RGB(255, 0, 0), RGB(0, 0, 255)
	for _, tt := range []struct {
		name string
		row  []Cell
		want string
	}{
		{"plain", []Cell{{Rune: 'a'}, {Rune: ' '}}, "a "},
		{"one style", []Cell{{'a', red, blue, 0}, {'b', red, blue, 0}}, "\x1b[38;2;255;0;0;48;2;0;0;255mab\x1b[m"},
		{"only the changed colour", []Cell{{'a', red, blue, 0}, {'b', blue, blue, 0}}, "\x1b[38;2;255;0;0;48;2;0;0;255ma\x1b[38;2;0;0;255mb\x1b[m"},
		{"blank keeps the text colour", []Cell{{'a', red, blue, 0}, {' ', blue, blue, 0}, {'b', red, blue, 0}}, "\x1b[38;2;255;0;0;48;2;0;0;255ma b\x1b[m"},
		{"clear bold preserves colours", []Cell{{'a', red, blue, Bold}, {'b', red, blue, 0}}, "\x1b[1;38;2;255;0;0;48;2;0;0;255ma\x1b[22mb\x1b[m"},
		{"reset fg preserves bg", []Cell{{'a', red, blue, 0}, {'b', 0, blue, 0}}, "\x1b[38;2;255;0;0;48;2;0;0;255ma\x1b[39mb\x1b[m"},
		{"reset bg preserves fg", []Cell{{'a', red, blue, 0}, {'b', red, 0, 0}}, "\x1b[38;2;255;0;0;48;2;0;0;255ma\x1b[49mb\x1b[m"},
	} {
		if got := string(AppendANSI(nil, tt.row)); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWritePlainMatchesAppend(t *testing.T) {
	fg, bg := Hex("#DDB979"), Hex("#1B1B2C")
	if fg != RGB(0xDD, 0xB9, 0x79) || bg != RGB(0x1B, 0x1B, 0x2C) {
		t.Fatalf("Hex mismatch: fg=%#x bg=%#x", fg, bg)
	}
	if Hex("bad") != 0 || Hex("#12345z") != 0 {
		t.Fatal("invalid Hex did not return 0")
	}
	sample := "♠♥♣♦ ←→↑↓ —…− ’▸◆✦ 世A"
	want, err := Append(nil, Style(fg, bg, Bold)+sample+"\x1b[m")
	if err != nil {
		t.Fatal(err)
	}
	got := make([]Cell, len(want))
	n := WritePlain(got, sample, fg, bg, Bold)
	if n != len(want) || !slices.Equal(got, want) {
		t.Fatalf("WritePlain mismatch: n=%d want=%d\ngot=%v\nwant=%v", n, len(want), got, want)
	}
	if w := PlainWidth(sample); w != len(want) {
		t.Fatalf("PlainWidth=%d want %d", w, len(want))
	}
}
