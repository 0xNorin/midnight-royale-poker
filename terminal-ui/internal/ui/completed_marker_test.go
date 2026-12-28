package ui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/progress"
)

func completedCardModel(t *testing.T, screen, characterID string) *Model {
	t.Helper()
	path := filepath.Join(t.TempDir(), "save.json")
	data := progress.NewData()
	data.Earn(progress.GrandRivieraHotel, characterID, progress.FinalArtworkImage)
	if err := progress.NewStore(path).Save(data); err != nil {
		t.Fatal(err)
	}
	assets := fixture().Assets
	assets.Faces[characterID] = testArt(faceColumns, faceRows, "F")
	return New(Config{
		Screen:               screen,
		Character:            characterID,
		SavePath:             path,
		AdultContentAccepted: true,
	}, assets)
}

func plainLineSegment(t *testing.T, m *Model, y, x, width int) string {
	t.Helper()
	lines := strings.Split(ansi.Strip(m.render().String()), "\n")
	if y < 0 || y >= len(lines) || x < 0 || x+width > len([]rune(lines[y])) {
		t.Fatalf("segment outside %dx%d frame: y=%d x=%d width=%d", m.W, m.H, y, x, width)
	}
	return string([]rune(lines[y])[x : x+width])
}

func TestCompletedMarkerReservesCardHeaderAboveUnchangedFace(t *testing.T) {
	for _, size := range [][2]int{{100, 35}, {104, 40}, {104, 50}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			m := completedCardModel(t, "select", "amy")
			m.resize(size[0], size[1])
			tileX := (size[0] - 94) / 2
			_, tileY := m.collectionBadge(newCanvas(m.W, m.H, m.theme().BG), m.theme())
			header := plainLineSegment(t, m, tileY+1, tileX+1, 28)
			if !strings.Contains(header, "COMPLETED") {
				t.Fatalf("upper-right COMPLETED marker missing: %q", header)
			}
			if strings.Contains(header, "F") {
				t.Fatalf("COMPLETED overlaid the face row: %q", header)
			}
			for row := 0; row < faceRows; row++ {
				if got := plainLineSegment(t, m, tileY+2+row, tileX+1, 28); got != strings.Repeat("F", 28) {
					t.Fatalf("face row %d moved/resized/overlaid: %q", row, got)
				}
			}
			if strings.Contains(plainView(m), "COMPLETE") && !strings.Contains(plainView(m), "COMPLETED") {
				t.Fatal("legacy COMPLETE status was rendered instead of exact COMPLETED label")
			}
			// COMPLETED marker is rendered in bold retro gold (#DDB979) on the card header strip.
			wantGold := paint(" COMPLETED ", "#DDB979", "#28223D", true)
			if !m.render().shows(tileY+1, wantGold) {
				t.Fatal("COMPLETED marker is not rendered in retro gold")
			}
		})
	}
}

func TestCompletionMarkerSurvivesReplay(t *testing.T) {
	m := completedCardModel(t, "select", "amy")
	m.Config.Demo = false
	m.playAgain()
	if !m.Characters[0].Completed || !m.Save.Character(progress.GrandRivieraHotel, "amy").Completed {
		t.Fatal("replay removed proven completion")
	}
	m.goScreen("select")
	if !strings.Contains(plainView(m), "COMPLETED") {
		t.Fatal("selection marker disappeared after replay")
	}
}
