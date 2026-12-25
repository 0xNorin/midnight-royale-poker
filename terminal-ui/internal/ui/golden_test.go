package ui

// Golden frames pin what the player sees. Every frame is compared cell by cell
// (glyph, colours, weight), never byte by byte, so an optimization may emit
// different escape sequences but may not change a single visible cell.
//
//	go test ./internal/ui -run Golden            compare
//	go test ./internal/ui -run Golden -update    accept an intended change
//
// A mismatch writes the frame to $TMPDIR/midnight-golden/<name>.ans; cat it in a
// TrueColor terminal to see what changed.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"midnight-royale/assets"
	"midnight-royale/internal/art"
	"midnight-royale/internal/game"
	"midnight-royale/internal/introanim"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/run"
)

var updateGolden = flag.Bool("update", false, "rewrite testdata/golden.txt")

const goldenPath = "testdata/golden.txt"

var shippedAssets = sync.OnceValues(func() (*Assets, error) {
	a, err := LoadAssets(assets.Art)
	if err != nil {
		return nil, err
	}
	if err := a.LoadPoses(assets.Poses); err != nil {
		return nil, err
	}
	if err := a.LoadCheckIn(assets.CheckIn); err != nil {
		return nil, err
	}
	return a, nil
})

func init() { Version = "2.1.1" } // golden frames must survive a version bump

func realAssets(tb testing.TB) *Assets {
	tb.Helper()
	a, err := shippedAssets()
	if err != nil {
		tb.Fatal(err)
	}
	return a
}

type frameCell struct{ glyph, style string }

// frameCells resolves a frame to visible cells: SGR state is applied, not
// compared, and the foreground of a blank cell is ignored because nobody can
// see it.
func frameCells(tb testing.TB, frame string) [][]frameCell {
	tb.Helper()
	var out [][]frameCell
	for _, line := range strings.Split(frame, "\n") {
		var row []frameCell
		fg, bg, link, attrs := "", "", "", [10]bool{}
		state := byte(0)
		for len(line) > 0 {
			seq, width, n, next := ansi.DecodeSequence(line, state, nil)
			state = next
			line = line[n:]
			if width == 0 {
				if strings.HasPrefix(seq, "\x1b]8;") {
					// Accept OSC 8 hyperlinks (\x1b]8;<params>;<uri><ST/BEL>)
					// and record the active target in cell style so golden
					// frames also verify link destinations.
					rest := strings.TrimPrefix(seq, "\x1b]8;")
					rest = strings.TrimSuffix(rest, "\x1b\\")
					rest = strings.TrimSuffix(rest, "\a")
					if _, uri, ok := strings.Cut(rest, ";"); ok {
						link = uri
						continue
					}
					tb.Fatalf("frame contains malformed OSC 8 sequence %q", seq)
				}
				if !strings.HasPrefix(seq, "\x1b[") || !strings.HasSuffix(seq, "m") {
					tb.Fatalf("frame contains a non-SGR sequence %q", seq)
				}
				p := strings.Split(strings.ReplaceAll(seq[2:len(seq)-1], ":", ";"), ";")
				for i := 0; i < len(p); i++ {
					v, _ := strconv.Atoi(p[i])
					switch {
					case v == 0:
						fg, bg, attrs = "", "", [10]bool{}
					case v == 38 && i+4 < len(p):
						fg = strings.Join(p[i+2:i+5], ",")
						i += 4
					case v == 48 && i+4 < len(p):
						bg = strings.Join(p[i+2:i+5], ",")
						i += 4
					case v == 39:
						fg = ""
					case v == 49:
						bg = ""
					case v == 22:
						attrs[1], attrs[2] = false, false
					case v < 10:
						attrs[v] = true
					case v >= 30 && v < 38 || v >= 90 && v < 98:
						fg = p[i]
					case v >= 40 && v < 48 || v >= 100 && v < 108:
						bg = p[i]
					default:
						tb.Fatalf("frame uses unexpected SGR %q", seq)
					}
				}
				continue
			}
			style := fmt.Sprint(fg, "/", bg, "/", attrs)
			if seq == "\u00a0" {
				seq = " " // looks the same
			}
			if seq == " " {
				style = "/" + bg
			}
			if link != "" {
				style += "/href=" + link
			}
			row = append(row, frameCell{seq, style})
			for ; width > 1; width-- {
				row = append(row, frameCell{})
			}
		}
		out = append(out, row)
	}
	return out
}

func frameHash(tb testing.TB, m *Model) string {
	tb.Helper()
	cells := frameCells(tb, m.View().Content)
	if len(cells) != m.H {
		tb.Fatalf("frame has %d rows, want %d", len(cells), m.H)
	}
	h := sha256.New()
	for y, row := range cells {
		if len(row) != m.W {
			tb.Fatalf("frame row %d is %d cells, want %d", y, len(row), m.W)
		}
		for _, c := range row {
			fmt.Fprint(h, c.glyph, "\x00", c.style, "\x01")
		}
		h.Write([]byte{'\n'})
	}
	// Click targets are part of the frame: same cells, same controls.
	for _, hit := range m.render().Hits {
		fmt.Fprintln(h, hit)
	}
	return fmt.Sprintf("%x", h.Sum(nil)[:12])
}

type goldenRecorder struct {
	t      *testing.T
	frames []string // name + hash, in order
	models map[string]string
}

func (g *goldenRecorder) snap(name string, m *Model) {
	g.t.Helper()
	g.frames = append(g.frames, name+" "+frameHash(g.t, m))
	g.models[name] = m.View().Content
}

func goldenModel(tb testing.TB, screen string, w, h int, edit func(*Config)) *Model {
	tb.Helper()
	c := Config{Screen: screen, DisableSave: true, DeterministicSeed: 4242, AdultContentAccepted: true}
	if edit != nil {
		edit(&c)
	}
	m := New(c, realAssets(tb).Clone())
	m.resize(w, h)
	return m
}

func TestGoldenFrames(t *testing.T) {
	parts := []struct {
		name   string
		record func(*goldenRecorder)
	}{
		{"100x35", func(g *goldenRecorder) { goldenScreens(g, 100, 35) }},
		{"104x40", func(g *goldenRecorder) { goldenScreens(g, 104, 40) }},
		{"141x52", func(g *goldenRecorder) { goldenScreens(g, 141, 52) }},
		{"small", goldenSmall},
		{"play", goldenHand},
	}
	recorders := make([]*goldenRecorder, len(parts))
	t.Run("record", func(t *testing.T) {
		for i, part := range parts {
			t.Run(part.name, func(t *testing.T) {
				t.Parallel()
				recorders[i] = &goldenRecorder{t: t, models: map[string]string{}}
				part.record(recorders[i])
			})
		}
	})
	all := &goldenRecorder{t: t, models: map[string]string{}}
	for _, g := range recorders {
		all.frames = append(all.frames, g.frames...)
		maps.Copy(all.models, g.models)
	}
	all.finish()
}

// goldenScreens records every screen, dialog and focus state at one size.
func goldenScreens(g *goldenRecorder, w, h int) {
	t := g.t
	at := func(name string) string { return fmt.Sprintf("%dx%d/%s", w, h, name) }

	m := goldenModel(t, "opening", w, h, nil)
	for _, phase := range []struct {
		name string
		sec  float64
	}{
		{"phase-prism", 0.6},
		{"phase-reveal", 2.2},
		{"phase-settled", introanim.SettledTime},
	} {
		m.setOpeningTime(phase.sec)
		g.snap(at("opening/"+phase.name), m)
	}
	m.setOpeningTime(introanim.SettledTime)
	m.OpeningFocus = 1
	g.snap(at("opening/help-focus"), m)
	m.openQuitConfirm()
	g.snap(at("opening/quit"), m)

	for _, col := range Collections() {
		id := string(col.ID)
		m = goldenModel(t, "collection", w, h, func(c *Config) { c.Collection = id })
		g.snap(at("collection/"+id), m)
		m.goScreen("select")
		for page := range 4 {
			m.selectCharacter(page * 3)
			g.snap(at(fmt.Sprintf("select/%s/%d", id, page)), m)
		}
		for f := 1; f <= len(m.selectButtons()); f++ {
			m.SelectFocus = f
			g.snap(at(fmt.Sprintf("select/%s/focus%d", id, f)), m)
		}
		m.goScreen("intro")
		g.snap(at("intro/"+id), m)
	}

	m = goldenModel(t, "settings", w, h, nil)
	for i := range m.settingsFocusCount() {
		m.Setting = i
		g.snap(at(fmt.Sprintf("settings/%d", i)), m)
	}

	m = goldenModel(t, "gallery", w, h, nil)
	g.snap(at("gallery/empty"), m)
	for _, image := range []int{2, 3, 5} {
		m.Save.Earn(progress.GrandRivieraHotel, "amy", image)
		m.Save.Earn(progress.GrandRivieraHotel, "ruby", image)
	}
	m.goScreen("gallery")
	g.snap(at("gallery/overview"), m)
	m.GalleryDetail = true
	m.GalleryScroll = 7
	g.snap(at("gallery/detail"), m)

	for _, screen := range []string{"opening", "collection", "select", "gallery", "intro", "game", "settings"} {
		m = goldenModel(t, screen, w, h, nil)
		if screen == "opening" {
			m.setOpeningTime(introanim.SettledTime)
		}
		m.openModal("help")
		g.snap(at("help/"+screen), m)
		m.scrollHelp(12)
		g.snap(at("help-scrolled/"+screen), m)
	}

	m = goldenModel(t, "game", w, h, nil)
	m.openModal("pause")
	for i := range pauseItems() {
		m.ModalFocus = i
		g.snap(at(fmt.Sprintf("pause/%d", i)), m)
	}
	m.HoverID = "quit"
	g.snap(at("pause/hover"), m)
	m.openQuitToMenuConfirm()
	g.snap(at("quit-to-menu"), m)

	m = goldenModel(t, "game", w, h, nil)
	m.requestExit()
	g.snap(at("exit"), m)

	for _, phase := range PhaseOrder {
		for _, ascii := range []bool{false, true} {
			m = goldenModel(t, "game", w, h, func(c *Config) { c.Demo, c.Phase, c.ASCII = true, phase, ascii })
			g.snap(at(fmt.Sprintf("demo/%s/ascii=%t", phase, ascii)), m)
		}
	}
	m = goldenModel(t, "select", w, h, func(c *Config) { c.ASCII = true })
	g.snap(at("ascii/select"), m)

	m = New(Config{Screen: "opening", DisableSave: true}, realAssets(t).Clone())
	m.resize(w, h)
	m.goScreen(adultContentScreen)
	g.snap(at("adult-content"), m)
}

// goldenSmall records what windows below the playable size show.
func goldenSmall(g *goldenRecorder) {
	t := g.t
	for _, size := range [][2]int{{99, 40}, {104, 34}, {80, 24}, {40, 12}, {20, 5}, {1, 1}} {
		m := goldenModel(t, "select", size[0], size[1], nil)
		g.snap(fmt.Sprintf("small/%dx%d", size[0], size[1]), m)
		m.requestExit()
		g.snap(fmt.Sprintf("small/%dx%d/exit", size[0], size[1]), m)
	}
}

// goldenHand plays seeded hands through the real handlers, recording every
// frame a player would see: the deal, each decision, the exchange, the reveal.
func goldenHand(g *goldenRecorder) {
	t := g.t
	m := goldenModel(t, "game", 104, 40, func(c *Config) { c.Character = "ruby" })
	n := 0
	snap := func(what string) { n++; g.snap(fmt.Sprintf("play/%03d-%s", n, what), m) }
	snap("start")
	for reveal := range 4 {
		m.Reveal = (reveal + 1) * 3
		snap("drawer")
	}
	m.Reveal = m.geometry().DrawerH
	for range 5 {
		m.Update(dealMsg{})
		snap("deal")
	}
	for hand := range 6 {
		discards := hand % 6
		for step := 0; step < 60; step++ {
			if m.opponentRevealPending {
				snap("reveal-pause")
				m.completeOpponentReveal()
				snap("showdown")
				m.Showdown.ShowMine = true
				snap("showdown-mine")
				m.clearShowdown()
			}
			before, phase := m.Hand, m.Game.Phase()
			goldenStep(t, m, discards)
			snap(fmt.Sprintf("p%d", phase))
			if m.Modal != "" || m.Hand != before {
				break
			}
			for m.revealPending {
				m.Update(revealMsg{})
				snap("flip")
			}
		}
		if m.Modal != "" {
			break
		}
	}
	for stage := run.MinLevel; stage <= run.MaxLevel; stage++ {
		m = goldenModel(t, "game", 104, 40, func(c *Config) { c.Character = "ruby"; c.Stage = stage })
		m.Game.ForceBustForFixture(game.Opponent)
		m.resolveLevelEnd()
		snap("cleared")
		if m.Modal == "victory" {
			m.Modal = ""
			snap("victory-art")
			continue
		}
		m.applyLevelTransition()
		snap("next-level")
	}
}

// goldenStep advances the match by one decision, by either side.
func goldenStep(t *testing.T, m *Model, discards int) {
	t.Helper()
	m.skipDealReveal()
	var err error
	switch {
	case m.Game.Phase() == game.HandResult && m.Game.Result().MatchOver:
		m.resolveLevelEnd()
	case m.Game.Phase() == game.HandResult:
		err = m.nextRealHand()
	case m.Game.Actor() == game.Opponent:
		err = m.applyOpponentDecision(context.Background())
	case m.Game.Phase() == game.Drawing:
		err = m.applyHumanDraw(discardSelection(discards))
	default:
		action, amount := playthroughAction(m)
		err = m.applyHumanAction(action, amount)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func (g *goldenRecorder) finish() {
	g.t.Helper()
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			g.t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, []byte(strings.Join(g.frames, "\n")+"\n"), 0o644); err != nil {
			g.t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(goldenPath)
	if err != nil {
		g.t.Fatal(err)
	}
	want := map[string]string{}
	for s := bufio.NewScanner(bytes.NewReader(raw)); s.Scan(); {
		name, hash, _ := strings.Cut(s.Text(), " ")
		want[name] = hash
	}
	dir := filepath.Join(os.TempDir(), "midnight-golden")
	bad := 0
	for _, f := range g.frames {
		name, hash, _ := strings.Cut(f, " ")
		if want[name] == hash {
			delete(want, name)
			continue
		}
		delete(want, name)
		bad++
		path := filepath.Join(dir, strings.ReplaceAll(name, "/", "_")+".ans")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(path, []byte(g.models[name]+"\x1b[0m\n"), 0o644)
		if bad <= 20 {
			g.t.Errorf("frame %s changed; see %s", name, path)
		}
	}
	for name := range want {
		g.t.Errorf("golden frame %s is no longer produced", name)
	}
	if bad > 20 {
		g.t.Errorf("%d frames changed in total", bad)
	}
}

// TestGoldenArtwork pins every pixel of all 180 scenes, 36 faces, the
// collection plaques and the neon intro.
func TestGoldenArtwork(t *testing.T) {
	const path = "testdata/artwork.txt"
	a := realAssets(t)
	var out []string
	add := func(name string, a *art.Art) {
		if err := a.Load(); err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		c := newCanvas(a.Width, a.Height, "#000000")
		c.art(0, 0, a, 0, a.Height)
		for _, row := range frameCells(t, c.String()) {
			for _, c := range row {
				fmt.Fprint(h, c.glyph, "\x00", c.style, "\x01")
			}
			h.Write([]byte{'\n'})
		}
		out = append(out, fmt.Sprintf("%s %x", name, h.Sum(nil)[:12]))
	}
	for _, ch := range ShippedCharacters() {
		for stage := 1; stage <= 5; stage++ {
			key := artKey(ch.ID, stage)
			add("scene/"+key, a.Art[key])
		}
		add("face/"+ch.ID, a.Faces[ch.ID])
	}
	for _, col := range Collections() {
		add("collection/"+col.Art, a.Collections[col.Art])
	}
	add("intro", a.Intro)
	got := strings.Join(out, "\n") + "\n"
	if *updateGolden {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		w := strings.Split(string(want), "\n")
		for i, line := range out {
			if i >= len(w) || w[i] != line {
				t.Errorf("artwork changed: %s", line)
			}
		}
	}
}
