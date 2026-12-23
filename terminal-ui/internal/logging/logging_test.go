package logging

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatesAndBoundsSize(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenWithLimits(dir, "app.log", 256, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		l.Printf("line %d %s", i, strings.Repeat("x", 40))
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 3 { // app.log + .1 + .2
		t.Fatalf("too many rotated files: %d", len(entries))
	}
	// The current file must contain the last line written.
	cur, err := os.ReadFile(filepath.Join(dir, "app.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(cur), "line 59") {
		t.Fatalf("current log missing the latest line:\n%s", cur)
	}
	// A rotated file must exist (rotation actually happened).
	if _, err := os.Stat(filepath.Join(dir, "app.log.1")); err != nil {
		t.Fatalf("expected rotated file app.log.1: %v", err)
	}
}

func TestDebugGated(t *testing.T) {
	dir := t.TempDir()
	l, _ := Open(dir, "app.log")
	l.Printf("always")
	l.Debugf("hidden")
	l.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, "app.log"))
	if strings.Contains(string(raw), "hidden") {
		t.Fatal("debug line logged without debug mode")
	}
}
