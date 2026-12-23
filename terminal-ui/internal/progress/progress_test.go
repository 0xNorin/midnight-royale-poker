package progress

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	s := NewStore(path)
	data := NewData()
	data.Earn(GrandRivieraHotel, "amy", 2)
	data.Preferences = Preferences{ReducedMotion: true, ASCII: false, ScrollStep: 4}
	if err := s.Save(data); err != nil {
		t.Fatal(err)
	}
	loaded, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := loaded.Character(GrandRivieraHotel, "amy"); got.Completed || !reflect.DeepEqual(got.EarnedImages, []int{2}) {
		t.Fatalf("earned progress changed: %+v", got)
	}
	if !loaded.Preferences.ReducedMotion || loaded.Preferences.ScrollStep != 4 {
		t.Fatalf("preferences lost: %+v", loaded.Preferences)
	}
}

func TestV1MigrationPreservesCompletionPreferencesAndBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	v1 := map[string]any{
		"version": 1,
		"characters": map[string]any{
			"amy":      map[string]any{"owned": true, "won_hands": 6, "stage": 4, "completed": false},
			"scarlett": map[string]any{"owned": true, "won_hands": 20, "stage": 5, "completed": true},
		},
		"preferences": map[string]any{"reduced_motion": true, "ascii": true, "scroll_step": 2},
	}
	b, _ := json.Marshal(v1)
	writeFile(t, path, string(b))

	s := NewStore(path)
	data, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if data.Version != CurrentVersion {
		t.Fatalf("version = %d, want %d", data.Version, CurrentVersion)
	}
	amy := data.Character(GrandRivieraHotel, "amy")
	if amy.Completed {
		t.Fatalf("amy completion changed: %+v", amy)
	}
	if len(amy.EarnedImages) != 0 {
		t.Fatalf("legacy level/gallery fields should not infer images: %+v", amy)
	}
	scarlett := data.Character(GrandRivieraHotel, "scarlett")
	if !scarlett.Completed || !reflect.DeepEqual(scarlett.EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatalf("scarlett completion migration wrong: %+v", scarlett)
	}
	if !data.Preferences.ReducedMotion || data.Preferences.ScrollStep != 2 {
		t.Fatalf("preferences not migrated: %+v", data.Preferences)
	}
	// A recoverable backup of the v1 file must exist.
	if _, err := os.Stat(path + ".v1.bak"); err != nil {
		t.Fatalf("migration backup missing: %v", err)
	}
	// The migrated current-version data must have been written back.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var onDisk Data
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.Version != CurrentVersion {
		t.Fatalf("migration not written back: version=%d", onDisk.Version)
	}
}

func TestCompletionNeverInferredFromStage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	v1 := map[string]any{
		"version": 1,
		"characters": map[string]any{
			"amy": map[string]any{"owned": true, "won_hands": 30, "stage": 5, "completed": false},
		},
		"preferences": map[string]any{},
	}
	b, _ := json.Marshal(v1)
	writeFile(t, path, string(b))
	data, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := data.Character(GrandRivieraHotel, "amy"); got.Completed || len(got.EarnedImages) != 0 {
		t.Fatal("completion was inferred from a highest-image field")
	}
}

func TestCorruptSaveIsReportedAndNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	writeFile(t, path, "{not json")
	s := NewStore(path)
	if _, err := s.Load(); err == nil {
		t.Fatal("corrupt save loaded without error")
	}
	if err := s.Save(NewData()); err == nil {
		t.Fatal("corrupt save was overwritten")
	}
}

func TestUnsupportedVersionPreservesOriginal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	writeFile(t, path, `{"version": 99, "characters": {}}`)
	s := NewStore(path)
	if _, err := s.Load(); err == nil {
		t.Fatal("unsupported version loaded")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != `{"version": 99, "characters": {}}` {
		t.Fatal("original save was modified")
	}
}

func TestV2OwnedIsBackedUpButNotMigratedAsPurchaseAuthority(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	writeFile(t, path, `{"version":2,"characters":{"jenny":{"owned":true,"completed":false},"sophie":{"owned":true,"completed":true}},"preferences":{"scroll_step":3}}`)
	data, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := data.Character(GrandRivieraHotel, "sophie"); !got.Completed || !reflect.DeepEqual(got.EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatal("completion was not preserved")
	}
	if _, err := os.Stat(path + ".v2.bak"); err != nil {
		t.Fatalf("v2 backup missing: %v", err)
	}
	migrated, err := os.ReadFile(path)
	if err != nil || bytes.Contains(migrated, []byte(`"owned"`)) {
		t.Fatalf("migrated v5 retained local ownership: %s err=%v", migrated, err)
	}
}

func TestMigrationBackupCollisionPreservesEveryOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	unrelated := []byte("unrelated existing backup bytes")
	if err := os.WriteFile(path+".v3.bak", unrelated, 0o600); err != nil {
		t.Fatal(err)
	}
	original := []byte(`{"version":3,"characters":{"jenny":{"completed":true}},"preferences":{"scroll_step":3}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(path).Load(); err != nil {
		t.Fatal(err)
	}
	base, err := os.ReadFile(path + ".v3.bak")
	if err != nil || !bytes.Equal(base, unrelated) {
		t.Fatalf("existing backup changed: %q err=%v", base, err)
	}
	collision, err := os.ReadFile(path + ".v3.bak.1")
	if err != nil || !bytes.Equal(collision, original) {
		t.Fatalf("current original not retained separately: %q err=%v", collision, err)
	}
}
