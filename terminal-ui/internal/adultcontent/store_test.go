package adultcontent

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFirstRunAcceptRestartRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "MidnightRoyale", FileName)
	first := NewStore(path)
	accepted, err := first.Status()
	if err != nil || accepted {
		t.Fatalf("first status = %v, %v; want false, nil", accepted, err)
	}
	if err := first.Accept(); err != nil {
		t.Fatal(err)
	}
	restarted := NewStore(path)
	accepted, err = restarted.Status()
	if err != nil || !accepted {
		t.Fatalf("restart status = %v, %v; want true, nil", accepted, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{\n  \"version\": 1,\n  \"adult_content_accepted\": true\n}\n" {
		t.Fatalf("unexpected record:\n%s", raw)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("record mode = %o, want 600", info.Mode().Perm())
		}
	}
}

func TestInvalidAcceptanceFailsClosedAndIsPreserved(t *testing.T) {
	for _, content := range []string{
		`{"version":1,"adult_content_accepted":false}`,
		`{"version":2,"adult_content_accepted":true}`,
		`{"version":1,"adult_content_accepted":true,"buyer_id":"not-allowed"}`,
		`not json`,
	} {
		t.Run(strings.ReplaceAll(content, "/", "_"), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), FileName)
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			store := NewStore(path)
			if accepted, err := store.Status(); err == nil || accepted {
				t.Fatalf("invalid record status = %v, %v", accepted, err)
			}
			if err := store.Accept(); err == nil {
				t.Fatal("invalid record was overwritten")
			}
			raw, _ := os.ReadFile(path)
			if string(raw) != content {
				t.Fatal("invalid record changed")
			}
		})
	}
}

func TestPersistenceFailureDoesNotCreateAcceptance(t *testing.T) {
	dir := t.TempDir()
	blockedParent := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blockedParent, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(blockedParent, FileName)
	store := NewStore(path)
	if err := store.Accept(); err == nil {
		t.Fatal("persistence failure was ignored")
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("acceptance unexpectedly exists")
	}
}

func TestConcurrentAcceptanceWinnerCleansLosingTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, FileName)
	store := NewStore(path)
	store.renameFile = func(_, destination string) error {
		if err := NewStore(destination).Accept(); err != nil {
			return err
		}
		return os.ErrExist
	}

	if err := store.Accept(); err != nil {
		t.Fatalf("concurrent accepted winner should satisfy acceptance: %v", err)
	}
	accepted, err := store.Status()
	if err != nil || !accepted {
		t.Fatalf("winner status = %v, %v; want true, nil", accepted, err)
	}
	temps, err := filepath.Glob(filepath.Join(dir, ".adult-content-*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temps) != 0 {
		t.Fatalf("losing temporary acceptance was orphaned: %v", temps)
	}
}
