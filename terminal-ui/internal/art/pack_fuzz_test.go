package art

import (
	"midnight-royale/internal/cell"
	"testing"
)

func TestPackRejectsAmbiguousIndex(t *testing.T) {
	var p Packer
	if err := p.AddText("logo", "x"); err != nil {
		t.Fatal(err)
	}
	valid := p.Bytes()
	for n := range len(valid) {
		if _, err := Open(valid[:n]); err == nil {
			t.Fatalf("truncation at %d accepted", n)
		}
	}
	if _, err := Open(append(valid, 1)); err == nil {
		t.Error("unindexed payload accepted")
	}
	if err := p.AddText("logo", "y"); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p.Bytes()); err == nil {
		t.Error("duplicate picture replaced original")
	}
	var bad Packer
	if err := bad.Add("empty", &Packed{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(bad.Bytes()); err == nil {
		t.Error("empty scene accepted")
	}
}

func FuzzPack(f *testing.F) {
	var p Packer
	if err := p.AddText("title", "X"); err != nil {
		f.Fatal(err)
	}
	f.Add(p.Bytes())
	a, err := Parse("\x1b[38;2;10;20;30;48;2;40;50;60m▀")
	if err != nil {
		f.Fatal(err)
	}
	packed, err := Pack(a)
	if err != nil {
		f.Fatal(err)
	}
	p = Packer{}
	if err := p.Add("portrait", packed); err != nil {
		f.Fatal(err)
	}
	f.Add(p.Bytes())
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 8192 {
			return
		}
		index, err := Open(b)
		if err != nil {
			return
		}
		budget := 16384
		for _, a := range index {
			budget -= a.Width * a.Height
			if budget < 0 {
				return
			}
			if a.Load() != nil {
				continue
			}
			row := make([]cell.Cell, a.Width)
			for y := range a.Height {
				a.Row(row, y)
			}
		}
	})
}
