package progress

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestInterruptedSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	store := NewStore(path)
	original := NewData()
	original.Earn(GrandRivieraHotel, "amy", 3)
	if err := store.Save(original); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, ".save-crashed.tmp"), "{")
	loaded, err := store.Load()
	if err != nil || len(loaded.Character(GrandRivieraHotel, "amy").EarnedImages) == 0 {
		t.Fatal(loaded, err)
	}
	err = store.replace([]byte("incomplete"), func(tmp *os.File, b []byte) (int, error) {
		n, err := tmp.Write(b[:2])
		if err != nil {
			return n, err
		}
		return n, syscall.ENOSPC
	})
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("previous save lost", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatal("temporary file leaked", entries, err)
	}
}

func FuzzSave(f *testing.F) {
	for v := 1; v <= 6; v++ {
		f.Add([]byte(fmt.Sprintf(`{"version":%d,"characters":{"amy":{"completed":true}}}`, v)))
	}
	f.Add([]byte(`{"version":5,"collections":{"a":{"characters":{"b":{"earned_images":[7,4,2,4]}}}}}`))
	f.Add([]byte(`{"version":`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 32768 {
			return
		}
		path := filepath.Join(t.TempDir(), "save.json")
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		s := NewStore(path)
		d, err := s.Load()
		if err != nil {
			if !errors.Is(s.Save(NewData()), ErrUnsafeOverwrite) {
				t.Fatal("unsafe overwrite")
			}
			if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, raw) {
				t.Fatal("rejected save changed", err)
			}
			return
		}
		var prev []byte
		for i := range 2 {
			if err := s.Save(d); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(path)
			if err != nil || i == 1 && !bytes.Equal(prev, b) {
				t.Fatal("unstable save", err)
			}
			prev = b
			d, err = NewStore(path).Load()
			if err != nil {
				t.Fatal(err)
			}
		}
	})
}
