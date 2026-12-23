package ui

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
)

func realProgressModel(t *testing.T, path string) *Model {
	t.Helper()
	m := New(Config{
		Screen:               "select",
		Character:            "amy",
		SavePath:             path,
		ReducedMotion:        true,
		DeterministicSeed:    41,
		AdultContentAccepted: true,
	}, fixture().Assets)
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	return m
}

func earnedImages(m *Model, characterID string) []int {
	return m.Save.Character(progress.GrandRivieraHotel, characterID).EarnedImages
}

func bustOpponent(t *testing.T, m *Model) {
	t.Helper()
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
}

func TestLegitimateStageTwoReachPersistsBeforeContinueAndReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := realProgressModel(t, path)
	bustOpponent(t, m)
	if got := earnedImages(m, "amy"); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("immediate stage-2 earned images = %v, want [2]", got)
	}
	if m.Stage != 1 || m.LevelTransition.NextLevel != 2 {
		t.Fatalf("test did not stop before Continue: stage=%d transition=%+v", m.Stage, m.LevelTransition)
	}
	reloaded := New(Config{Screen: "select", Character: "amy", SavePath: path, AdultContentAccepted: true}, fixture().Assets)
	if got := earnedImages(reloaded, "amy"); !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("reloaded stage-2 earned images = %v, want [2]", got)
	}
}

func TestStageReachUnlocksAreCumulativeAcrossLossReplayAndRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := realProgressModel(t, path)
	for next := 2; next <= 4; next++ {
		bustOpponent(t, m)
		if next < 4 {
			m.applyLevelTransition()
		}
	}
	if got := earnedImages(m, "amy"); !reflect.DeepEqual(got, []int{2, 3, 4}) {
		t.Fatalf("partial earned images = %v, want [2 3 4]", got)
	}
	m.applyLevelTransition()
	m.Game.ForceBustForFixture(game.Human)
	m.resolveLevelEnd()
	m.applyLevelTransition()
	m.playAgain()
	if got := earnedImages(m, "amy"); !reflect.DeepEqual(got, []int{2, 3, 4}) {
		t.Fatalf("loss/replay removed earned images: %v", got)
	}
	reloaded := New(Config{Screen: "select", Character: "amy", SavePath: path, AdultContentAccepted: true}, fixture().Assets)
	if got := earnedImages(reloaded, "amy"); !reflect.DeepEqual(got, []int{2, 3, 4}) {
		t.Fatalf("restart removed earned images: %v", got)
	}
}

func TestFinalVictoryEarnsImageFiveAndCompletesImmediately(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := realProgressModel(t, path)
	m.Stage = 4
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	bustOpponent(t, m)
	cp := m.Save.Character(progress.GrandRivieraHotel, "amy")
	if !cp.Completed || !reflect.DeepEqual(cp.EarnedImages, []int{2, 3, 4, 5}) {
		t.Fatalf("final victory progress = %+v, want completed with all four images", cp)
	}
	if !m.character().Completed || m.Stage != 5 || m.Phase != "victory" {
		t.Fatalf("completion not reflected immediately: completed=%t stage=%d phase=%s", m.character().Completed, m.Stage, m.Phase)
	}
}

func TestArtworkAloneNeverEarnsGalleryProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := New(Config{
		Screen:               "select",
		Character:            "jenny",
		SavePath:             path,
		AdultContentAccepted: true,
	}, fixture().Assets)
	if got := earnedImages(m, "jenny"); len(got) != 0 {
		t.Fatalf("embedded artwork granted Gallery progress: %v", got)
	}
}

func TestDemoCannotPersistEarnedProgressAndImplicitDevPathsAreIsolated(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	assets := fixture().Assets

	production := New(Config{Screen: "select", AdultContentAccepted: true}, assets)
	development := New(Config{Screen: "select", Dev: true, AdultContentAccepted: true}, assets)
	demo := New(Config{Screen: "select", Demo: true, AdultContentAccepted: true}, assets)
	if production.Store == nil || development.Store == nil || demo.Store == nil {
		t.Fatal("implicit progress stores were not initialized")
	}
	if production.Store.Path() == development.Store.Path() || production.Store.Path() == demo.Store.Path() {
		t.Fatalf("production/dev paths overlap: prod=%q dev=%q demo=%q", production.Store.Path(), development.Store.Path(), demo.Store.Path())
	}
	if development.Store.Path() != demo.Store.Path() {
		t.Fatalf("DEV and fixture-demo should share only the isolated development namespace: %q != %q", development.Store.Path(), demo.Store.Path())
	}

	demo.markCompleted()
	if _, err := os.Stat(demo.Store.Path()); !os.IsNotExist(err) {
		t.Fatalf("demo emitted real progress at %q: %v", demo.Store.Path(), err)
	}
}

func TestDeveloperVisualStageChangesDoNotEarnAndExplicitQAPathWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "explicit-qa-save.json")
	m := New(Config{
		Screen:               "select",
		Dev:                  true,
		SavePath:             path,
		AdultContentAccepted: true,
	}, fixture().Assets)
	if m.Store == nil || m.Store.Path() != path {
		t.Fatalf("explicit QA path was replaced: store=%v", m.Store)
	}
	for i := 0; i < 8; i++ {
		m.devKey("f6")
	}
	m.devKey("f9")
	m.devKey("f7")
	if got := earnedImages(m, "amy"); len(got) != 0 {
		t.Fatalf("developer visual stage/forced-bust fixtures earned images: %v", got)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("visual stage cycling wrote progress: %v", err)
	}
}

func TestConfiguredVisualStageCannotBecomeEarnedProgress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "visual-stage-save.json")
	m := New(Config{
		Screen:               "select",
		Stage:                4,
		SavePath:             path,
		AdultContentAccepted: true,
	}, fixture().Assets)
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	bustOpponent(t, m)
	if got := earnedImages(m, "amy"); len(got) != 0 {
		t.Fatalf("configured visual stage became progress: %v", got)
	}
	if m.character().Completed {
		t.Fatal("configured visual stage produced COMPLETED")
	}
}
