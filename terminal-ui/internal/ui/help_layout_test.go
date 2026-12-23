package ui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// 2.0.1 Stage 4: help layout regressions. They run in BOTH builds, because the
// panel geometry and the wrapping rule are shared: a line that does not fit, or
// a body row that eats the scrollbar column, is a defect in either experience.

type helpCase struct {
	name  string
	setup func(*Model)
}

func helpLayoutCases() []helpCase {
	return []helpCase{
		{"collection", func(m *Model) { m.goScreen("collection") }},
		{"gallery", func(m *Model) { m.goScreen("gallery") }},
		{"intro", func(m *Model) { m.goScreen("intro") }},
		{"settings", func(m *Model) { m.goScreen("settings") }},
	}
}

var helpSizes = [][2]int{{100, 35}, {104, 40}}

// Every authored help line fits the panel body at both supported sizes.
func TestHelpLinesFitThePanelBody(t *testing.T) {
	for _, size := range helpSizes {
		for _, tc := range helpLayoutCases() {
			m := fixture()
			tc.setup(m)
			m.resize(size[0], size[1])
			body := m.helpContentWidth()
			for _, line := range m.helpLines() {
				if width := ansi.StringWidth(line); width > body {
					t.Fatalf("%s at %dx%d: line needs %d columns, body is %d: %q",
						tc.name, size[0], size[1], width, body, line)
				}
			}
		}
	}
}

// The panel keeps its frame and its scrollbar column: help text is drawn inside
// the body and never over the bar or the border.
func TestHelpPanelKeepsItsScrollbarColumn(t *testing.T) {
	for _, size := range helpSizes {
		for _, tc := range helpLayoutCases() {
			m := fixture()
			tc.setup(m)
			m.resize(size[0], size[1])
			m.key("f1")
			if m.Modal != "help" {
				t.Fatalf("%s at %dx%d: help did not open", tc.name, size[0], size[1])
			}
			x, y, w, h := m.helpGeometry()
			lines := m.render().lines()
			barRows := m.helpViewHeight()
			for i := 0; i < h; i++ {
				row := []rune(ansi.Strip(lines[y+i]))
				if len(row) < x+w {
					t.Fatalf("%s at %dx%d: row %d is %d cells wide, panel ends at %d",
						tc.name, size[0], size[1], i, len(row), x+w)
				}
				if i == 0 || i == h-1 {
					continue // the corner rows carry the panel's rounded ends
				}
				if got := row[x+w-1]; got != '│' && got != '|' {
					t.Fatalf("%s at %dx%d: panel border at row %d is %q", tc.name, size[0], size[1], i, string(got))
				}
				// The scrollbar only occupies the body rows it scrolls.
				if i < 4 || i >= 4+barRows {
					continue
				}
				if got := row[x+w-2]; got != '│' && got != '┃' && got != '|' && got != '#' {
					t.Fatalf("%s at %dx%d: scrollbar column overwritten at row %d by %q",
						tc.name, size[0], size[1], i, string(got))
				}
			}
		}
	}
}

// Wrapping is real: a long body line is broken into complete rows, keeps every
// word, and never touches a section heading or a blank separator.
func TestWrapHelpLinesKeepsEveryWord(t *testing.T) {
	sentence := "A run that you leave early is over. Progress and preferences are separate; a finished run keeps its score and its images safely."
	for _, width := range []int{76, 60, 40} {
		wrapped := wrapHelpLines([]string{"§Section", "", sentence, ""}, width)
		if wrapped[0] != "§Section" || wrapped[1] != "" || wrapped[len(wrapped)-1] != "" {
			t.Fatalf("width %d: headings and blank lines were rewritten: %q", width, wrapped)
		}
		if len(wrapped) < 3 {
			t.Fatalf("width %d: a %d-column sentence was not wrapped: %q", width, ansi.StringWidth(sentence), wrapped)
		}
		for _, line := range wrapped {
			if ansi.StringWidth(line) > width {
				t.Fatalf("width %d: line is %d columns: %q", width, ansi.StringWidth(line), line)
			}
		}
		joined := strings.Join(strings.Fields(strings.Join(wrapped, " ")), " ")
		if !strings.Contains(joined, sentence) {
			t.Fatalf("width %d: words were lost:\n%s", width, strings.Join(wrapped, "\n"))
		}
	}
}

// Scrolling reaches the whole document: every body line is visible at some
// scroll position, at the minimum supported size.
func TestScrollingReachesEveryHelpLine(t *testing.T) {
	for _, tc := range helpLayoutCases() {
		m := fixture()
		tc.setup(m)
		m.resize(100, 35)
		m.key("f1")
		lines := append([]string(nil), m.helpLines()...)
		seen := make(map[string]bool, len(lines))
		for {
			frame := ansi.Strip(m.View().Content)
			for _, line := range lines {
				if line == "" {
					continue
				}
				if strings.Contains(frame, strings.TrimPrefix(line, "§")) {
					seen[line] = true
				}
			}
			if m.HelpScroll >= max(0, len(lines)-m.helpViewHeight()) {
				break
			}
			m.key("down")
		}
		for _, line := range lines {
			if line == "" {
				continue
			}
			if !seen[line] {
				t.Fatalf("%s: never visible while scrolling: %q", tc.name, line)
			}
		}
	}
}
