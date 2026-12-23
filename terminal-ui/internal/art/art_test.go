package art

import (
	"bytes"
	"math/rand/v2"
	"testing"

	"midnight-royale/internal/cell"
)

func TestParseCarriesColoursAcrossARow(t *testing.T) {
	a, err := Parse("\x1b[38;2;12;34;56m\x1b[48;2;78;90;12m▀▚\n\x1b[1;38;2;1;2;3m▄▀\n\x1b[0m\n")
	if err != nil {
		t.Fatal(err)
	}
	if a.Width != 2 || a.Height != 2 {
		t.Fatalf("size %dx%d, want 2x2", a.Width, a.Height)
	}
	if got, want := a.At(1, 0), (cell.Cell{Rune: '▚', FG: cell.RGB(12, 34, 56), BG: cell.RGB(78, 90, 12)}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got, want := a.At(0, 1), (cell.Cell{Rune: '▄', FG: cell.RGB(1, 2, 3), Attr: cell.Bold}); got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// The codec must return every pixel unchanged, whatever the picture looks like.
func TestPixelsSurvivePacking(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	pictures := map[string]func(x, y, c int) byte{
		"black":    func(x, y, c int) byte { return 0 },
		"white":    func(x, y, c int) byte { return 255 },
		"gradient": func(x, y, c int) byte { return byte(3*x + 5*y + 40*c) },
		"noise":    func(x, y, c int) byte { return byte(r.Uint32()) },
		"extremes": func(x, y, c int) byte { return byte(r.IntN(2) * 255) },
		"edges":    func(x, y, c int) byte { return byte((x / 5 % 2) * 200) },
	}
	for name, at := range pictures {
		for _, size := range [][2]int{{1, 2}, {2, 2}, {3, 4}, {28, 28}, {60, 40}} {
			w, h := size[0], size[1]
			px := make([]byte, 0, 3*w*h)
			for i := range cap(px) {
				px = append(px, at(i/3%w, i/3/w, i%3))
			}
			back, err := decodePixels(encodePixels(px, w, h), w, h)
			if err != nil || !bytes.Equal(back, px) {
				t.Errorf("%s %dx%d changed (%v)", name, w, h, err)
			}
		}
	}
}

func TestPackRoundTrip(t *testing.T) {
	picture, err := Parse("\x1b[38;2;1;2;3m\x1b[48;2;4;5;6m▀▀\n\x1b[38;2;1;2;3;48;2;9;9;9m▀\x1b[38;2;7;8;9m▀\n")
	if err != nil {
		t.Fatal(err)
	}
	packed, err := Pack(picture)
	if err != nil {
		t.Fatal(err)
	}
	var p Packer
	if err := p.Add("half", packed); err != nil {
		t.Fatal(err)
	}
	if err := p.AddText("text", "a█\n✦b\n"); err != nil {
		t.Fatal(err)
	}
	pack, err := Open(p.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for y := range 2 {
		for x := range 2 {
			if got, want := pack["half"].At(x, y), picture.At(x, y); got != want {
				t.Errorf("cell %d,%d = %+v, want %+v", x, y, got, want)
			}
		}
	}
	if got := pack["text"].At(0, 1).Rune; got != '✦' {
		t.Errorf("text picture shows %q", got)
	}
	if _, err := Pack(pack["text"]); err == nil {
		t.Error("a picture with letters was packed as pixels")
	}
}

func BenchmarkDecodeScene(b *testing.B) {
	r := rand.New(rand.NewPCG(3, 4))
	px := make([]byte, 96*144*3)
	for i := range px {
		px[i] = byte(i/900 + r.IntN(24))
	}
	data := encodePixels(px, 96, 144)
	for b.Loop() {
		decodePixels(data, 96, 144)
	}
}
