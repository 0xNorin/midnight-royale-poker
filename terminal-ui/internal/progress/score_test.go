package progress

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordBestKeepsHighest(t *testing.T) {
	d := NewData()
	if !d.RecordBest(GrandRivieraHotel, "amy", 8750) {
		t.Fatal("first record must change state")
	}
	if !d.RecordBest(GrandRivieraHotel, "amy", 9000) {
		t.Fatal("higher record must change state")
	}
	if d.RecordBest(GrandRivieraHotel, "amy", 5000) {
		t.Fatal("weaker replay must not lower the record")
	}
	got, ok := d.Best(GrandRivieraHotel, "amy")
	if !ok || got != 9000 {
		t.Fatalf("Best = (%d, %v), want (9000, true)", got, ok)
	}
	if d.ScoreVersion != RoyalScoreVersion {
		t.Fatalf("ScoreVersion = %d, want %d", d.ScoreVersion, RoyalScoreVersion)
	}
}

func TestBestAbsentUntilRecorded(t *testing.T) {
	d := NewData()
	if _, ok := d.Best(GrandRivieraHotel, "amy"); ok {
		t.Fatal("no best should be reported before a recorded run")
	}
}

func TestBestZeroIsARealResult(t *testing.T) {
	d := NewData()
	if !d.RecordBest(GrandRivieraHotel, "amy", 0) {
		t.Fatal("a zero score must still be recorded")
	}
	got, ok := d.Best(GrandRivieraHotel, "amy")
	if !ok || got != 0 {
		t.Fatalf("Best = (%d, %v), want (0, true)", got, ok)
	}
}

func TestCollectionScoreSumsRecordedBests(t *testing.T) {
	d := NewData()
	d.RecordBest(GrandRivieraHotel, "amy", 9000)
	d.RecordBest(GrandRivieraHotel, "chloe", 9750)
	sum, recorded := d.CollectionScore(GrandRivieraHotel)
	if sum != 18750 || recorded != 2 {
		t.Fatalf("CollectionScore = (%d, %d), want (18750, 2)", sum, recorded)
	}
}

func TestScoreKeptSeparateFromCompletion(t *testing.T) {
	d := NewData()
	d.Earn(GrandRivieraHotel, "sophie", FinalArtworkImage) // completed, no score yet
	if _, ok := d.Best(GrandRivieraHotel, "sophie"); ok {
		t.Fatal("completion must not imply a score")
	}
	if !d.Character(GrandRivieraHotel, "sophie").Completed {
		t.Fatal("completion was lost")
	}
}

func TestV4SaveWithoutScoresMigratesWithoutInventing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	v4 := map[string]any{
		"version": 4,
		"collections": map[string]any{
			GrandRivieraHotel: map[string]any{
				"characters": map[string]any{
					"sophie": map[string]any{"earned_images": []int{2, 3, 4, 5}, "completed": true},
				},
			},
		},
		"preferences": map[string]any{"scroll_step": 3},
	}
	b, _ := json.Marshal(v4)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !data.Character(GrandRivieraHotel, "sophie").Completed {
		t.Fatal("completed status lost on load")
	}
	if _, ok := data.Best(GrandRivieraHotel, "sophie"); ok {
		t.Fatal("pre-score save invented a best")
	}
	if data.ScoreVersion != 0 {
		t.Fatalf("ScoreVersion = %d, want 0 for a pre-score save", data.ScoreVersion)
	}
}

func TestCollectionScoreForIgnoresUnknownCharacters(t *testing.T) {
	d := NewData()
	d.RecordBest(GrandRivieraHotel, "amy", 9000)
	d.RecordBest(GrandRivieraHotel, "chloe", 9750)
	d.RecordBest(GrandRivieraHotel, "removed-character", 10000) // stray saved entry
	sum, recorded := d.CollectionScoreFor(GrandRivieraHotel, []string{"amy", "chloe"})
	if sum != 18750 || recorded != 2 {
		t.Fatalf("CollectionScoreFor = (%d, %d), want (18750, 2)", sum, recorded)
	}
}

func TestV4MigrationPreservesProgressAndRecordedScores(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	original := []byte(`{"version":4,"score_version":1,"collections":{"grand-riviera-hotel":{"characters":{"amy":{"earned_images":[2,3,4,5],"completed":true,"best_score":8750}}}},"preferences":{"scroll_step":3}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if data.Version != CurrentVersion {
		t.Fatalf("version = %d, want %d", data.Version, CurrentVersion)
	}
	if !data.Character(GrandRivieraHotel, "amy").Completed {
		t.Fatal("completed status lost on v4 migration")
	}
	if got, ok := data.Best(GrandRivieraHotel, "amy"); !ok || got != 8750 {
		t.Fatalf("recorded best = (%d, %v), want (8750, true)", got, ok)
	}
	if _, err := os.Stat(path + ".v4.bak"); err != nil {
		t.Fatalf("v4 migration backup missing: %v", err)
	}
	raw, _ := os.ReadFile(path)
	var onDisk Data
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatal(err)
	}
	if onDisk.Version != CurrentVersion {
		t.Fatalf("migration not written back: version=%d", onDisk.Version)
	}
}

func TestV4MigrationNeverInventScores(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	original := []byte(`{"version":4,"collections":{"grand-riviera-hotel":{"characters":{"sophie":{"earned_images":[2,3,4,5],"completed":true}}}},"preferences":{"scroll_step":3}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !data.Character(GrandRivieraHotel, "sophie").Completed {
		t.Fatal("completed status lost on v4 migration")
	}
	if _, ok := data.Best(GrandRivieraHotel, "sophie"); ok {
		t.Fatal("v4 save without a score invented a best")
	}
	if data.ScoreVersion != 0 {
		t.Fatalf("ScoreVersion = %d, want 0 for a pre-score v4 save", data.ScoreVersion)
	}
}

func TestRollbackProtectionWritesScoresUnderVersionFive(t *testing.T) {
	d := NewData()
	d.RecordBest(GrandRivieraHotel, "amy", 8750)
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	if err := NewStore(path).Save(d); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	var header struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &header); err != nil {
		t.Fatal(err)
	}
	if header.Version != 5 {
		t.Fatalf("scores written under version %d, want 5 (a 1.2.0 client supports only <=4 and would silently drop the new fields)", header.Version)
	}
}

func TestIncompatibleScoreVersionFailsLoadAndPreservesBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	original := []byte(`{"version":5,"score_version":99,"collections":{"grand-riviera-hotel":{"characters":{"amy":{"earned_images":[2,3,4,5],"completed":true,"best_score":8750}}}},"preferences":{"scroll_step":3}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	if _, err := store.Load(); err == nil {
		t.Fatal("a load of an unsupported score_version must fail")
	}
	if err := store.Save(NewData()); err == nil {
		t.Fatal("a save after a failed load must be refused")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("original bytes were overwritten after a failed load\n got: %s\nwant: %s", got, original)
	}
}

func TestUnversionedBestScoreFailsLoadAndPreservesBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	original := []byte(`{"version":5,"collections":{"grand-riviera-hotel":{"characters":{"amy":{"earned_images":[2,3,4,5],"completed":true,"best_score":8750}}}},"preferences":{"scroll_step":3}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	if _, err := store.Load(); err == nil {
		t.Fatal("a load of best_score without score_version must fail")
	}
	if err := store.Save(NewData()); err == nil {
		t.Fatal("a save after a failed load must be refused")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("original bytes were overwritten after a failed load\n got: %s\nwant: %s", got, original)
	}
}

func TestV4UnversionedBestScoreFailsLoadAndPreservesBytes(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	original := []byte(`{"version":4,"collections":{"grand-riviera-hotel":{"characters":{"amy":{"earned_images":[2,3,4,5],"completed":true,"best_score":8750}}}},"preferences":{"scroll_step":3}}`)
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	if _, err := store.Load(); err == nil {
		t.Fatal("a v4 load of best_score without score_version must fail")
	}
	if err := store.Save(NewData()); err == nil {
		t.Fatal("a save after a failed load must be refused")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("original bytes were overwritten after a failed load\n got: %s\nwant: %s", got, original)
	}
}

func TestV5ScoredSaveLoadsWithBestIntact(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	d := NewData()
	d.RecordBest(GrandRivieraHotel, "amy", 8750)
	if err := NewStore(path).Save(d); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := loaded.Best(GrandRivieraHotel, "amy"); !ok || got != 8750 {
		t.Fatalf("Best = (%d, %v), want (8750, true)", got, ok)
	}
	if loaded.ScoreVersion != RoyalScoreVersion {
		t.Fatalf("ScoreVersion = %d, want %d", loaded.ScoreVersion, RoyalScoreVersion)
	}
}

func TestSaveRefusesIncompatibleScoreData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	d := NewData()
	d.ScoreVersion = 99
	best := 8750
	d.Collections[GrandRivieraHotel] = CollectionProgress{
		Characters: map[string]CharacterProgress{
			"amy": {EarnedImages: []int{2, 3, 4, 5}, Completed: true, BestScore: &best},
		},
	}
	if err := NewStore(path).Save(d); err == nil {
		t.Fatal("a save of an unsupported score_version must be refused")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a refused save must not create the file: %v", err)
	}
}
