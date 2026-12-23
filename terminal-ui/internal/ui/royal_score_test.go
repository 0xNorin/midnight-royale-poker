package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/progress"
)

// scoredModel builds a non-demo model with a real (empty) save and progress
// eligibility enabled, so Royal Score recording is exercised against disk.
func scoredModel(t *testing.T) *Model {
	t.Helper()
	path := filepath.Join(t.TempDir(), "save.json")
	if err := progress.NewStore(path).Save(progress.NewData()); err != nil {
		t.Fatal(err)
	}
	m := New(Config{
		Screen:               "select",
		Collection:           string(CollectionGrandRivieraHotel),
		SavePath:             path,
		AdultContentAccepted: true,
	}, fixture().Assets)
	m.progressEligible = true
	return m
}

// victoryModalText renders just the victory modal onto a fresh canvas and
// returns the ANSI-stripped frame, avoiding a full screen render.
func victoryModalText(m *Model) string {
	c := newCanvas(m.W, m.H, m.theme().BG)
	m.victoryModal(c, m.theme())
	return ansi.Strip(c.String())
}

func TestBeginRunResetsDeductions(t *testing.T) {
	m := scoredModel(t)
	m.runLostHands = 3
	m.runLostStages = 2
	m.thisRunScore = 9999
	m.runNewBest = true
	m.runCompletedCollection = true
	m.beginRun()
	if m.runLostHands != 0 || m.runLostStages != 0 || m.thisRunScore != 0 || m.runNewBest || m.runCompletedCollection {
		t.Fatalf("beginRun did not reset: hands=%d stages=%d score=%d newBest=%v completed=%v",
			m.runLostHands, m.runLostStages, m.thisRunScore, m.runNewBest, m.runCompletedCollection)
	}
}

func TestDeductionsAccumulateAcrossTransitions(t *testing.T) {
	m := scoredModel(t)
	m.beginRun()
	m.countLostHand()
	m.countLostHand()
	m.countLostStage() // e.g. retreat from level 2
	m.countLostStage() // e.g. retry at level 1 — keeps adding
	if m.runLostHands != 2 || m.runLostStages != 2 {
		t.Fatalf("deductions = (%d, %d), want (2, 2)", m.runLostHands, m.runLostStages)
	}
	if got, want := m.currentRoyalScore(), 10000-2*250-2*1000; got != want {
		t.Fatalf("currentRoyalScore = %d, want %d", got, want)
	}
}

func TestDeductionsNotCountedWhenNotEligible(t *testing.T) {
	m := scoredModel(t)
	m.progressEligible = false
	m.beginRun()
	m.countLostHand()
	m.countLostStage()
	if m.runLostHands != 0 || m.runLostStages != 0 {
		t.Fatalf("ineligible run counted deductions: (%d, %d)", m.runLostHands, m.runLostStages)
	}
}

func TestRecordRunScorePersistsHighestAndFlagsNewBest(t *testing.T) {
	m := scoredModel(t)
	m.beginRun()
	m.runLostHands = 5 // 10000 - 5*250 = 8750
	m.recordRunScore()
	if m.thisRunScore != 8750 || !m.runNewBest {
		t.Fatalf("first run: score=%d newBest=%v, want 8750 true", m.thisRunScore, m.runNewBest)
	}
	ns := progressNamespace(CollectionGrandRivieraHotel)
	if got, ok := m.Save.Best(ns, "amy"); !ok || got != 8750 {
		t.Fatalf("Best = (%d, %v), want (8750, true)", got, ok)
	}
	// A weaker replay must not lower the record.
	m.beginRun()
	m.runLostHands = 40 // 10000 - 40*250 = 0
	m.recordRunScore()
	if m.runNewBest {
		t.Fatal("weaker replay wrongly flagged a new best")
	}
	if got, _ := m.Save.Best(ns, "amy"); got != 8750 {
		t.Fatalf("Best lowered to %d", got)
	}
}

func TestRecordRunScoreZeroIsARealResult(t *testing.T) {
	m := scoredModel(t)
	m.beginRun()
	m.runLostHands = 100 // floored to zero
	m.recordRunScore()
	got, ok := m.Save.Best(progressNamespace(CollectionGrandRivieraHotel), "amy")
	if !ok || got != 0 {
		t.Fatalf("Best = (%d, %v), want (0, true)", got, ok)
	}
}

func TestAbandonedRunYieldsNoResult(t *testing.T) {
	m := scoredModel(t)
	m.beginRun()
	m.countLostHand()
	m.countLostStage()
	m.resetRunScore() // the abandonRun scoring path
	if m.runLostHands != 0 || m.runLostStages != 0 {
		t.Fatalf("abandoned run kept deductions: (%d, %d)", m.runLostHands, m.runLostStages)
	}
	if _, ok := m.Save.Best(progressNamespace(CollectionGrandRivieraHotel), "amy"); ok {
		t.Fatal("abandoned run recorded a score")
	}
}

func TestBestLabelEmptyUntilScored(t *testing.T) {
	m := scoredModel(t)
	if got := m.bestLabel(); got != "" {
		t.Fatalf("bestLabel = %q, want empty", got)
	}
	m.Save.RecordBest(progressNamespace(CollectionGrandRivieraHotel), "amy", 8750)
	if got := m.bestLabel(); got != "BEST 8,750" {
		t.Fatalf("bestLabel = %q, want %q", got, "BEST 8,750")
	}
}

func TestCollectionHighScoreLineGatedOnCompleteness(t *testing.T) {
	m := scoredModel(t)
	if _, ok := m.collectionHighScoreLine(); ok {
		t.Fatal("high score shown before the collection is complete")
	}
	ns := progressNamespace(CollectionGrandRivieraHotel)
	for _, ch := range m.roster() {
		m.Save.RecordBest(ns, ch.ID, 10000)
	}
	sum, recorded := m.collectionScore()
	if recorded != len(m.roster()) {
		t.Fatalf("recorded = %d, want %d", recorded, len(m.roster()))
	}
	line, ok := m.collectionHighScoreLine()
	if !ok || line != "HIGH SCORE: "+num(sum) {
		t.Fatalf("high score line = %q ok=%v", line, ok)
	}
}

func TestVictoryModalShowsScores(t *testing.T) {
	m := scoredModel(t)
	ns := progressNamespace(CollectionGrandRivieraHotel)
	m.Save.RecordBest(ns, "amy", 8750)
	m.thisRunScore = 9750
	m.runLostHands = 1
	m.runNewBest = true
	view := victoryModalText(m)
	for _, want := range []string{"THIS RUN", "CHARACTER BEST", "COLLECTION TOTAL", "9,750", "8,750", "NEW HIGH SCORE", "(1/12)"} {
		if !strings.Contains(view, want) {
			t.Fatalf("victory modal missing %q\n%s", want, view)
		}
	}
}

func TestVictoryModalShowsDeductionsAndCompletion(t *testing.T) {
	m := scoredModel(t)
	m.thisRunScore = 8750
	m.runLostHands = 5
	m.runLostStages = 0
	view := victoryModalText(m)
	if !strings.Contains(view, "5 lost hand") {
		t.Fatalf("deduction line missing lost-hand count\n%s", view)
	}

	m.runLostHands = 0
	m.runLostStages = 0
	m.runCompletedCollection = true
	view = victoryModalText(m)
	if !strings.Contains(view, "Congratulations!") {
		t.Fatalf("completion celebration missing\n%s", view)
	}
}

func TestBestLabelRenderedOnIntro(t *testing.T) {
	m := scoredModel(t)
	m.Save.RecordBest(progressNamespace(CollectionGrandRivieraHotel), "amy", 8750)
	m.Screen = "intro"
	if got := ansi.Strip(m.render().String()); !strings.Contains(got, "BEST 8,750") {
		t.Fatalf("BEST label missing from intro page\n%s", got)
	}
}

func TestHighScoreLineRenderedAboveCollectionBadge(t *testing.T) {
	m := scoredModel(t)
	render := func() string {
		c := newCanvas(m.W, m.H, m.theme().BG)
		m.collectionBadge(c, m.theme())
		return ansi.Strip(c.String())
	}
	if strings.Contains(render(), "HIGH SCORE") {
		t.Fatal("high score shown before the collection is complete")
	}
	ns := progressNamespace(CollectionGrandRivieraHotel)
	for _, ch := range m.roster() {
		m.Save.RecordBest(ns, ch.ID, 10000)
	}
	if got := render(); !strings.Contains(got, "HIGH SCORE: ") {
		t.Fatalf("high score line missing above the nameplate\n%s", got)
	}
}

func TestCollectionScoreIgnoresUnknownCharacters(t *testing.T) {
	m := scoredModel(t)
	ns := progressNamespace(CollectionGrandRivieraHotel)
	for _, ch := range m.roster() {
		m.Save.RecordBest(ns, ch.ID, 10000)
	}
	m.Save.RecordBest(ns, "removed-character", 10000) // stray saved entry
	sum, recorded := m.collectionScore()
	if recorded != len(m.roster()) {
		t.Fatalf("recorded = %d, want %d (unknown id leaked into the count)", recorded, len(m.roster()))
	}
	if sum != 10000*len(m.roster()) {
		t.Fatalf("sum = %d, want %d (unknown id leaked into the total)", sum, 10000*len(m.roster()))
	}
	if !m.collectionComplete() {
		t.Fatal("completion should be unaffected by an extra unknown entry")
	}
}

func TestVictoryModalCompletionNamesCollection(t *testing.T) {
	m := scoredModel(t)
	m.thisRunScore = 10000
	m.runCompletedCollection = true
	view := victoryModalText(m)
	for _, want := range []string{"Congratulations!", "You completed the Grand Riviera Hotel collection.", "COLLECTION TOTAL"} {
		if !strings.Contains(view, want) {
			t.Fatalf("victory completion missing %q\n%s", want, view)
		}
	}
	if strings.Contains(view, "COLLECTION COMPLETE") {
		t.Fatalf("stale completion message retained\n%s", view)
	}
}

func TestBestLabelAtTopRightKeepsBorderIntactAtMinimumSize(t *testing.T) {
	for _, screen := range []string{"intro"} {
		t.Run(screen, func(t *testing.T) {
			m := scoredModel(t)
			m.W = 100
			m.H = 35
			m.Screen = screen
			m.Save.RecordBest(progressNamespace(CollectionGrandRivieraHotel), "amy", 8750)
			c := m.render()
			y := m.introLayout().y
			lines := c.lines()
			top := ansi.Strip(lines[y])
			interior := ansi.Strip(lines[y+1])
			if !strings.Contains(top, "╭") || !strings.Contains(top, "╮") {
				t.Fatalf("top border overwritten:\n%q", top)
			}
			if strings.Contains(top, "BEST") {
				t.Fatalf("BEST label overwrote the top border row:\n%q", top)
			}
			if !strings.Contains(interior, "BEST 8,750") {
				t.Fatalf("BEST label missing from the top interior row:\n%q", interior)
			}
			runes := []rune(interior)
			best := -1
			for i := 0; i+len("BEST 8,750") <= len(runes); i++ {
				if string(runes[i:i+len("BEST 8,750")]) == "BEST 8,750" {
					best = i
					break
				}
			}
			if best < 0 {
				t.Fatalf("BEST label not located: %q", interior)
			}
			// The label is inset exactly two cells further left than the old
			// border-adjacent layout: "B" must sit at m.W-7-width+1 (its leading
			// pad at m.W-7-width, clearing the panel border at m.W-7).
			bestLabel := " BEST 8,750 "
			if want := m.W - 7 - ansi.StringWidth(bestLabel) + 1; best != want {
				t.Fatalf("BEST label x = %d, want %d (two cells left of the border)\n%q", best, want, interior)
			}
			// The panel's right border is the first │ after the label's trailing
			// pad; it must remain fully visible with exactly one gap cell.
			panelRight := -1
			for i := best + len("BEST 8,750"); i < len(runes); i++ {
				if runes[i] == '│' {
					panelRight = i
					break
				}
			}
			if panelRight < 0 {
				t.Fatalf("panel right border missing after the label: %q", interior)
			}
			if gap := panelRight - (best + len("BEST 8,750")); gap != 1 {
				t.Fatalf("gap between BEST label and right border = %d, want 1 (trailing pad)\n%q", gap, interior)
			}
			// The label is painted in the theme's Good colour, not Muted.
			if want := paint(bestLabel, m.theme().Good, m.theme().Panel, false); !c.shows(y+1, want) {
				t.Fatalf("BEST label not painted in the Good colour\n%q", lines[y+1])
			}
			if bad := paint(bestLabel, m.theme().Muted, m.theme().Panel, false); c.shows(y+1, bad) {
				t.Fatalf("BEST label still painted in the Muted colour")
			}
		})
	}
}
