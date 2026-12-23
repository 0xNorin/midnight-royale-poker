package ui

import (
	"path/filepath"
	"slices"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
)

func developerBustModel(t *testing.T, path string) *Model {
	t.Helper()
	m := New(Config{Screen: "select", Character: "amy", SavePath: path, Dev: true, AdultContentAccepted: true, DeterministicSeed: 41}, fixture().Assets)
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	m.goScreen("game")
	return m
}

func forceDeveloperBust(t *testing.T, m *Model, key string) {
	t.Helper()
	m.key("f12")
	if m.Modal != "developer" {
		t.Fatalf("F12 modal = %q, want developer", m.Modal)
	}
	m.key(key)
}

func assertGalleryProgress(t *testing.T, m *Model, path string, want []int, completed bool) {
	t.Helper()
	if cp := m.Save.Character(progress.GrandRivieraHotel, "amy"); !slices.Equal(cp.EarnedImages, want) || cp.Completed != completed {
		t.Fatalf("in-memory Gallery progress = %+v, want images %v completed=%t", cp, want, completed)
	}
	data, err := progress.NewStore(path).Load()
	if err != nil {
		t.Fatal(err)
	}
	if cp := data.Character(progress.GrandRivieraHotel, "amy"); !slices.Equal(cp.EarnedImages, want) || cp.Completed != completed {
		t.Fatalf("persisted Gallery progress = %+v, want images %v completed=%t", cp, want, completed)
	}
}

func TestDeveloperForcedBustCannotEarnProductionGallery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := developerBustModel(t, path)
	for level := 1; level <= 4; level++ {
		forceDeveloperBust(t, m, "f7")
		if level < 4 {
			m.applyLevelTransition()
		}
	}
	if m.Stage != 5 || m.Phase != "victory" {
		t.Fatalf("forced four-level run did not reach victory: stage=%d phase=%q", m.Stage, m.Phase)
	}
	assertGalleryProgress(t, m, path, nil, false)
}

func TestDeveloperForcedBustPreservesEarlierRealProgressWithoutFakeAwards(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := developerBustModel(t, path)
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	assertGalleryProgress(t, m, path, []int{2}, false)
	m.applyLevelTransition()

	for level := 2; level <= 4; level++ {
		forceDeveloperBust(t, m, "f7")
		if level < 4 {
			m.applyLevelTransition()
		}
	}
	assertGalleryProgress(t, m, path, []int{2}, false)
}

func TestDeveloperForcedHumanBustTaintsRunUntilRealReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := developerBustModel(t, path)
	forceDeveloperBust(t, m, "f8")
	m.applyLevelTransition()

	// A later advance in the same run remains ineligible even when it does not
	// itself pass through a developer key.
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	assertGalleryProgress(t, m, path, nil, false)

	m.playAgain()
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	assertGalleryProgress(t, m, path, []int{2}, false)
}
