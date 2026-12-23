package ui

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/game"
	"midnight-royale/internal/progress"
)

func plainView(m *Model) string { return ansi.Strip(m.render().String()) }

func openGallery(m *Model) { m.selectActivateID("gallery") }

func TestGalleryIsAlwaysASelectionActionAndEmptyCopyIsExact(t *testing.T) {
	buttons := fixture().selectButtons()
	if len(buttons) != 5 || buttons[1].id != "gallery" || buttons[1].label != "Gallery" || buttons[2].id != "collections" || buttons[2].label != "Collections" {
		t.Fatalf("selection actions = %+v, want Gallery then Collections after Continue", buttons)
	}
	for _, size := range [][2]int{{100, 35}, {104, 40}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := New(Config{Screen: "select", DisableSave: true, AdultContentAccepted: true}, fixture().Assets)
			m.resize(size[0], size[1])
			if !strings.Contains(plainView(m), "Gallery") {
				t.Fatal("selection did not render the Gallery action")
			}
			openGallery(m)
			if m.Screen != "gallery" {
				t.Fatalf("Gallery action opened %q", m.Screen)
			}
			plain := plainView(m)
			for _, exact := range []string{
				"GALLERY",
				"Your collection starts here.",
				"Win rounds to reveal character artwork and revisit it here.",
				"Back to Characters",
			} {
				if !strings.Contains(plain, exact) {
					t.Fatalf("%dx%d empty Gallery missing %q:\n%s", size[0], size[1], exact, plain)
				}
			}
			m.key("tab")
			if !strings.Contains(plainView(m), "Back to Characters") {
				t.Fatal("Tab hid the empty-state control")
			}
			m.key("esc")
			if m.Screen != "select" {
				t.Fatalf("empty Gallery Escape returned to %q", m.Screen)
			}
		})
	}
}

func TestGalleryOverviewShowsOnlyEarnedCharactersAndGenericLockedSlots(t *testing.T) {
	m := New(Config{Screen: "select", DisableSave: true, AdultContentAccepted: true}, fixture().Assets)
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 4)
	openGallery(m)
	plain := plainView(m)
	if !strings.Contains(plain, "Amy") || !strings.Contains(plain, "2/4") {
		t.Fatalf("earned character/count missing:\n%s", plain)
	}
	if strings.Contains(plain, "Chloe") {
		t.Fatalf("character without earned images appeared:\n%s", plain)
	}
	if strings.Count(plain, "NOT YET") != 2 {
		t.Fatalf("locked slots must be generic and total two, got view:\n%s", plain)
	}
	if !strings.Contains(plain, "IMAGE 2") || !strings.Contains(plain, "IMAGE 4") || strings.Contains(plain, "IMAGE 3") {
		t.Fatalf("overview exposed the wrong earned image labels:\n%s", plain)
	}
}

func TestGalleryDetailCyclesOnlyEarnedImagesAndEscapeReturnsInTwoSteps(t *testing.T) {
	m := New(Config{Screen: "select", DisableSave: true, AdultContentAccepted: true}, fixture().Assets)
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 4)
	m.Save.Earn(progress.GrandRivieraHotel, "chloe", 3)
	openGallery(m)
	m.key("enter")
	if plain := plainView(m); !strings.Contains(plain, "Amy · IMAGE 02 · STAGE 2") {
		t.Fatalf("first earned detail context missing:\n%s", plain)
	}
	m.key("right")
	if plain := plainView(m); !strings.Contains(plain, "Amy · IMAGE 04 · STAGE 4") {
		t.Fatalf("next earned detail did not skip locked image 3:\n%s", plain)
	}
	m.key("right")
	if plain := plainView(m); !strings.Contains(plain, "Chloe · IMAGE 03 · STAGE 3") {
		t.Fatalf("next earned detail did not cross characters:\n%s", plain)
	}
	if plain := plainView(m); !strings.Contains(plain, "←/→: Previous/next earned") || !strings.Contains(plain, "Tab:") {
		t.Fatalf("detail controls are not visible:\n%s", plain)
	}
	m.key("esc")
	if m.Screen != "gallery" || !strings.Contains(plainView(m), "2/4") {
		t.Fatalf("first Escape did not return to overview: screen=%s", m.Screen)
	}
	m.key("esc")
	if m.Screen != "select" {
		t.Fatalf("second Escape returned to %q", m.Screen)
	}
}

func TestGalleryBrowsingDoesNotMutateMatchOrAcceptStaleOpponentWork(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.json")
	m := realProgressModel(t, path)
	m.Screen = "game"
	m.Stage = 3
	m.Hand = 7
	m.Scroll = 11
	m.Selected = 2
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	// Move the real game to an opponent decision so the stale message would
	// advance it if Gallery failed to gate the async result.
	if m.Game.Actor() == game.Human {
		legal := m.Game.LegalActions(game.Human)
		if len(legal) == 0 {
			t.Fatal("real game supplied no human action")
		}
		if err := m.applyHumanAction(legal[0], 0); err != nil {
			t.Fatal(err)
		}
	}
	if m.Game.Actor() != game.Opponent {
		t.Fatalf("fixture did not reach opponent decision: %v", m.Game.Actor())
	}
	beforeGame := m.Game.Snapshot(game.Human)
	beforeSave := decodedProgressForUI(t, m.Save)
	beforeSelected, beforeStage, beforeHand, beforePhase, beforeScroll := m.Selected, m.Stage, m.Hand, m.Phase, m.Scroll
	staleEpoch, staleToken := m.opponentEpoch, m.Game.Token()

	m.goScreen("select")
	openGallery(m)
	m.key("enter")
	m.key("right")
	m.key("down")
	m.Update(opponentMsg{Epoch: staleEpoch, Token: staleToken, Action: game.Check})

	if m.Selected != beforeSelected || m.Stage != beforeStage || m.Hand != beforeHand || m.Phase != beforePhase || m.Scroll != beforeScroll {
		t.Fatalf("Gallery mutated match presentation: selected %d/%d stage %d/%d hand %d/%d phase %s/%s scroll %d/%d",
			m.Selected, beforeSelected, m.Stage, beforeStage, m.Hand, beforeHand, m.Phase, beforePhase, m.Scroll, beforeScroll)
	}
	if after := m.Game.Snapshot(game.Human); !reflect.DeepEqual(after, beforeGame) {
		t.Fatalf("Gallery/stale work mutated game:\nbefore=%+v\nafter=%+v", beforeGame, after)
	}
	if after := decodedProgressForUI(t, m.Save); !reflect.DeepEqual(after, beforeSave) {
		t.Fatalf("browsing mutated progression:\nbefore=%#v\nafter=%#v", beforeSave, after)
	}
}

func TestGalleryReturnRemembersSelectionActionAndDetailResizeClampsOwnScroll(t *testing.T) {
	m := New(Config{Screen: "select", DisableSave: true, AdultContentAccepted: true}, fixture().Assets)
	m.Save.Earn(progress.GrandRivieraHotel, "amy", 2)
	m.key("down")  // Continue
	m.key("right") // Gallery
	m.key("enter")
	if m.Screen != "gallery" {
		t.Fatalf("focused Gallery opened %q", m.Screen)
	}
	m.key("enter")
	m.resize(100, 35)
	m.key("end")
	if m.GalleryScroll != 42 {
		t.Fatalf("100x35 Gallery max scroll = %d, want 42", m.GalleryScroll)
	}
	for _, size := range [][2]int{{100, 35}, {104, 40}} {
		m.resize(size[0], size[1])
		canvas := m.render()
		for y, line := range canvas.lines() {
			if got := ansi.StringWidth(line); got != size[0] {
				t.Fatalf("%dx%d detail row %d width = %d", size[0], size[1], y, got)
			}
		}
	}
	if m.GalleryScroll != 37 {
		t.Fatalf("104x40 Gallery scroll did not clamp independently: %d", m.GalleryScroll)
	}
	m.key("esc")
	m.key("esc")
	m.key("down")
	if m.SelectFocus != 2 || m.SelectActionFocus != 2 {
		t.Fatalf("Gallery action focus was not remembered: focus=%d remembered=%d", m.SelectFocus, m.SelectActionFocus)
	}
	m.key("shift+tab")
	if m.SelectFocus != 1 {
		t.Fatalf("Shift+Tab did not return to Continue: %d", m.SelectFocus)
	}
}

func decodedProgressForUI(t *testing.T, data progress.Data) map[string]any {
	t.Helper()
	// Comparing the serialized public save shape also catches accidental
	// collection/progression mutations hidden behind map allocation details.
	raw := data.Character(progress.GrandRivieraHotel, "amy")
	return map[string]any{"earned": raw.EarnedImages, "completed": raw.Completed, "preferences": data.Preferences}
}
