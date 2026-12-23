package progress

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
)

const testCollectionID = "grand-riviera-hotel"

func decodedSave(t *testing.T, data Data) map[string]any {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func decodedEarnedImages(t *testing.T, data Data, collectionID, characterID string) []int {
	t.Helper()
	decoded := decodedSave(t, data)
	collections, _ := decoded["collections"].(map[string]any)
	collection, _ := collections[collectionID].(map[string]any)
	characters, _ := collection["characters"].(map[string]any)
	character, _ := characters[characterID].(map[string]any)
	raw, _ := character["earned_images"].([]any)
	images := make([]int, 0, len(raw))
	for _, value := range raw {
		image, _ := value.(float64)
		images = append(images, int(image))
	}
	return images
}

func TestGallerySaveSchemaStartsAtVersionFiveAndEmpty(t *testing.T) {
	data := NewData()
	if data.Version != 5 {
		t.Fatalf("version = %d, want 5", data.Version)
	}
	decoded := decodedSave(t, data)
	collections, ok := decoded["collections"].(map[string]any)
	if !ok || collections == nil {
		t.Fatalf("collections missing from v5 save: %#v", decoded)
	}
	if got := decodedEarnedImages(t, data, testCollectionID, "amy"); len(got) != 0 {
		t.Fatalf("new player inherited Gallery images: %v", got)
	}
}

func TestEarnAcceptsOnlyImagesTwoThroughFiveAndFinalIsCompletion(t *testing.T) {
	data := NewData()
	if data.Earn(testCollectionID, "amy", 1) || data.Earn(testCollectionID, "amy", 6) {
		t.Fatal("image 1 or an out-of-range image was accepted")
	}
	if !data.Earn(testCollectionID, "amy", 2) || data.Earn(testCollectionID, "amy", 2) {
		t.Fatal("image 2 was not additive/idempotent")
	}
	if !data.Earn(testCollectionID, "amy", 5) {
		t.Fatal("final image was not recorded")
	}
	cp := data.Character(testCollectionID, "amy")
	if !cp.Completed || !reflect.DeepEqual(cp.EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatalf("final image invariant = %+v", cp)
	}
}

func TestV1V2V3MigrationUsesOnlyProvenCompletion(t *testing.T) {
	for _, version := range []int{1, 2, 3} {
		t.Run(strconv.Itoa(version), func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "save.json")
			original := []byte(`{
  "version": ` + strconv.Itoa(version) + `,
  "characters": {
    "amy": {"owned": true, "stage": 5, "won_hands": 99, "completed": false},
    "scarlett": {"owned": false, "stage": 1, "won_hands": 0, "completed": true}
  },
  "preferences": {"reduced_motion": true, "ascii": true, "scroll_step": 2}
}
`)
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}

			data, err := NewStore(path).Load()
			if err != nil {
				t.Fatal(err)
			}
			if got := decodedEarnedImages(t, data, testCollectionID, "amy"); len(got) != 0 {
				t.Fatalf("ambiguous legacy fields unlocked images: %v", got)
			}
			if got := decodedEarnedImages(t, data, testCollectionID, "scarlett"); !reflect.DeepEqual(got, []int{2, 3, 4, 5}) {
				t.Fatalf("proven completion images = %v, want [2 3 4 5]", got)
			}
			if !data.Preferences.ReducedMotion || !data.Preferences.ASCII || data.Preferences.ScrollStep != 2 {
				t.Fatalf("preferences not preserved: %+v", data.Preferences)
			}
			backup, err := os.ReadFile(path + ".v" + strconv.Itoa(version) + ".bak")
			if err != nil {
				t.Fatalf("migration backup missing: %v", err)
			}
			if !bytes.Equal(backup, original) {
				t.Fatal("migration backup did not preserve the original bytes")
			}
		})
	}
}

func TestV4RoundTripPreservesUnknownCollectionReferences(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.json")
	original := `{
  "version": 4,
  "collections": {
    "future-hotel": {"characters": {"future-character": {"earned_images": [2, 4], "completed": false}}},
    "grand-riviera-hotel": {"characters": {"amy": {"earned_images": [2], "completed": false}}}
  },
  "preferences": {"scroll_step": 3}
}
`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	store := NewStore(path)
	data, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Save(data); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := decodedEarnedImages(t, reloaded, "future-hotel", "future-character"); !reflect.DeepEqual(got, []int{2, 4}) {
		t.Fatalf("future collection reference lost: %v", got)
	}
}
