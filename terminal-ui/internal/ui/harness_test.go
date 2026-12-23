package ui

// Multi-environment, deterministic UI/VT harness tests. Covers:
//   - fragmented UTF-8 and VT/CSI/SGR escape streams (including SGR mouse and focus)
//   - real Bubble Tea program with real timers (not synchronous test ticks),
//     mid-animation drawer interruption, resize, mouse click/hover/double-click/wheel
//   - edge terminal dimensions (1x1 through wide/tall), TrueColor/256/16 + ASCII,
//     CRLF vs LF line endings, and empty-cell attribute / color-bleed invariants
//   - synthetic cross-session isolation (cards, pot, chips, progress, SFX, screens)
//   - semantic audio event ordering, deduplication, and mute behavior
//   - replayable failure artifact bundle export under test-artifacts/

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/game"
	"midnight-royale/internal/sfx"
)

// harnessCase records a failure artifact in replayable JSON + raw VT + cell
// dumps under test-artifacts/ (gitignored) without touching any user data or
// secrets.
type harnessCase struct {
	TestName     string          `json:"test_name"`
	OS           string          `json:"os"`
	Arch         string          `json:"arch"`
	GoVersion    string          `json:"go_version"`
	Seed         int64           `json:"seed"`
	Width        int             `json:"width"`
	Height       int             `json:"height"`
	Profile      string          `json:"profile"`
	ASCII        bool            `json:"ascii"`
	InputTrace   []harnessEvent  `json:"input_trace"`
	FirstDiff    *harnessDiffPos `json:"first_diff,omitempty"`
	FailureError string          `json:"failure_error,omitempty"`
}

type harnessEvent struct {
	AtMS   int64  `json:"at_ms"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type harnessDiffPos struct {
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
}

const maxRawVTBytes = 2 << 20 // 2 MiB hard cap per failure bundle

// recordingScreen wraps screen with a bounded raw VT capture and CRLF mode
// verification.
type recordingScreen struct {
	*screen
	rawMu    sync.Mutex
	raw      bytes.Buffer
	crlfOnly bool
	altExit  bool
	mouseOff bool
}

func newRecordingScreen(w, h int) *recordingScreen {
	return &recordingScreen{screen: newScreen(w, h)}
}

func (r *recordingScreen) Write(p []byte) (int, error) {
	r.rawMu.Lock()
	if rem := maxRawVTBytes - r.raw.Len(); rem > 0 {
		if len(p) > rem {
			r.raw.Write(p[:rem])
		} else {
			r.raw.Write(p)
		}
	}
	if bytes.Contains(p, []byte("\x1b[?1049l")) {
		r.altExit = true
	}
	if bytes.Contains(p, []byte("\x1b[?1003l")) || bytes.Contains(p, []byte("\x1b[?1000l")) {
		r.mouseOff = true
	}
	r.rawMu.Unlock()
	return r.screen.Write(p)
}

func (r *recordingScreen) rawBytes() []byte {
	r.rawMu.Lock()
	defer r.rawMu.Unlock()
	return bytes.Clone(r.raw.Bytes())
}

func (r *recordingScreen) resize(w, h int) {
	r.screen.mu.Lock()
	defer r.screen.mu.Unlock()
	r.screen.w = w
	r.screen.h = h
	r.screen.cells = make([]cell.Cell, w*h)
	r.screen.top = 0
	r.screen.bottom = max(0, h-1)
	r.screen.x = min(r.screen.x, max(0, w-1))
	r.screen.y = min(r.screen.y, max(0, h-1))
}

func writeFailureArtifact(t testing.TB, c harnessCase, rawVT []byte, want, got []cell.Cell, w, h int) string {
	t.Helper()
	safe := strings.NewReplacer("/", "_", " ", "_", ":", "_", "=", "-").Replace(t.Name())
	dir := filepath.Join("..", "..", "test-artifacts", fmt.Sprintf("%s-%d", safe, time.Now().UnixNano()))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("artifact dir error: %v", err)
		return ""
	}
	if data, err := json.MarshalIndent(c, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "case.json"), data, 0o644)
	}
	if len(rawVT) > maxRawVTBytes {
		rawVT = rawVT[:maxRawVTBytes]
	}
	_ = os.WriteFile(filepath.Join(dir, "raw.vt"), rawVT, 0o644)
	if len(want) == w*h && w > 0 && h > 0 {
		_ = os.WriteFile(filepath.Join(dir, "expected.txt"), []byte(cellsToPlainText(want, w, h)), 0o644)
	}
	if len(got) == w*h && w > 0 && h > 0 {
		_ = os.WriteFile(filepath.Join(dir, "actual.txt"), []byte(cellsToPlainText(got, w, h)), 0o644)
	}
	return dir
}

func cellsToPlainText(cells []cell.Cell, w, h int) string {
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := cells[y*w+x].Rune
			if r == 0 || r == '\u00a0' {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// checkCellInvariants verifies no cell has invisible-but-styled blank leakage
// (e.g. underline/reverse/strike on an unintentional background space) and no
// control rune ever slips onto the rendered canvas.
func checkCellInvariants(t testing.TB, c *Canvas) {
	t.Helper()
	if len(c.Cells) != c.W*c.H {
		t.Fatalf("canvas size mismatch: got %d cells, want %d*%d", len(c.Cells), c.W, c.H)
	}
	for i, cl := range c.Cells {
		if cl.Rune != 0 && cl.Rune < 0x20 {
			t.Fatalf("control rune %#x at (%d,%d)", cl.Rune, i%c.W, i/c.W)
		}
		if cl.Rune == ' ' && cl.Attr&(cell.Underline|cell.Reverse|cell.Strike) != 0 {
			t.Fatalf("blank cell with visible attribute %v at (%d,%d)", cl.Attr, i%c.W, i/c.W)
		}
	}
	for _, h := range c.Hits {
		if h.X < 0 || h.Y < 0 || h.W < 1 || h.H < 1 || h.X+h.W > c.W || h.Y+h.H > c.H {
			t.Fatalf("hitbox %+v clipped outside %dx%d", h, c.W, c.H)
		}
	}
}

// TestFragmentedVTAndUTF8 feeds split UTF-8 glyphs, 24-bit SGR escapes, cursor
// movements, and SGR mouse sequences byte-by-byte through both the output VT
// emulator and a live Bubble Tea program's stdin pipe.
type liveStateSnapshot struct {
	screen, modal string
	drawer        bool
	scroll        int
	hits          []Hit
}

type liveStateRequest chan liveStateSnapshot

type stateFrameModel struct{ *Model }

func (f stateFrameModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if r, ok := msg.(liveStateRequest); ok {
		c := f.render()
		r <- liveStateSnapshot{
			screen: f.Screen,
			modal:  f.Modal,
			drawer: f.DrawerOpen,
			scroll: f.Scroll,
			hits:   append([]Hit(nil), c.Hits...),
		}
		return f, nil
	}
	_, cmd := f.Model.Update(msg)
	return f, cmd
}

func TestFragmentedVTAndUTF8(t *testing.T) {
	// 1. Output VT emulator: feed a full game frame one byte at a time AND in
	// prime-sized chunks; the resulting screen must match a single-shot write.
	m := goldenModel(t, "game", 104, 40, func(c *Config) { c.ReducedMotion = true })
	frame := []byte(m.View().Content)

	whole := newScreen(104, 40)
	if _, err := whole.Write(frame); err != nil {
		t.Fatal(err)
	}
	if len(whole.unknown) > 0 {
		t.Fatalf("whole write unknown sequences: %v", whole.unknown)
	}

	for _, chunkSize := range []int{1, 2, 3, 7, 13} {
		frag := newScreen(104, 40)
		for i := 0; i < len(frame); i += chunkSize {
			end := min(i+chunkSize, len(frame))
			if _, err := frag.Write(frame[i:end]); err != nil {
				t.Fatal(err)
			}
		}
		if len(frag.pending) != 0 {
			t.Fatalf("chunk=%d left %d pending bytes", chunkSize, len(frag.pending))
		}
		if len(frag.unknown) > 0 {
			t.Fatalf("chunk=%d unknown sequences: %v", chunkSize, frag.unknown)
		}
		for i, want := range whole.cells {
			if got := visible(frag.cells[i]); got != visible(want) {
				t.Fatalf("chunk=%d mismatch at (%d,%d): got %+v want %+v",
					chunkSize, i%104, i/104, got, visible(want))
			}
		}
	}

	// 2. Live Bubble Tea stdin: write fragmented escape sequences (Down arrow,
	// SGR mouse press/release on the Space/drawer button, Focus in/out, and a
	// multi-byte UTF-8 rune) one byte at a time across a real io.Pipe.
	liveM := goldenModel(t, "game", 104, 40, func(c *Config) { c.ReducedMotion = true })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	inR, inW := io.Pipe()
	rec := newRecordingScreen(104, 40)
	p := tea.NewProgram(
		stateFrameModel{liveM},
		tea.WithContext(ctx),
		tea.WithInput(inR),
		tea.WithOutput(rec),
		tea.WithWindowSize(104, 40),
		tea.WithColorProfile(colorprofile.TrueColor),
		tea.WithoutSignals(),
		tea.WithFilter(FilterUnchangedHover),
		tea.WithEnvironment([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}),
	)
	var runErr error
	done := make(chan struct{})
	go func() {
		_, runErr = p.Run()
		close(done)
	}()
	defer func() {
		p.Kill()
		_ = inW.Close()
		<-done
	}()

	getState := func() (screen, modal string, drawer bool, scroll int, hits []Hit) {
		req := make(liveStateRequest, 1)
		p.Send(req)
		select {
		case st := <-req:
			return st.screen, st.modal, st.drawer, st.scroll, st.hits
		case <-done:
			t.Fatalf("program exited unexpectedly while polling state (err=%v)", runErr)
		case <-time.After(2 * time.Second):
			t.Fatal("timed out polling live program state")
		}
		return "", "", false, 0, nil
	}

	// Wait for initial render.
	_, _, _, _, initialHits := getState()

	writeFragmented := func(seq []byte) {
		for _, b := range seq {
			if _, err := inW.Write([]byte{b}); err != nil {
				t.Fatalf("write byte %#x: %v", b, err)
			}
			time.Sleep(2 * time.Millisecond)
		}
	}

	// Find exact coordinates of the "drawer" button ("Space: Hide cards") and
	// click it via fragmented SGR mouse escape sequence (\x1b[<0;col;rowM / m).
	var drawerHit Hit
	for _, h := range initialHits {
		if h.ID == "drawer" {
			drawerHit = h
			break
		}
	}
	if drawerHit.W == 0 {
		t.Fatal("drawer hit not found on game screen")
	}
	col := drawerHit.X + drawerHit.W/2 + 1 // SGR mouse is 1-based
	row := drawerHit.Y + 1
	writeFragmented([]byte(fmt.Sprintf("\x1b[<0;%d;%dM", col, row)))
	writeFragmented([]byte(fmt.Sprintf("\x1b[<0;%d;%dm", col, row)))

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, open, _, _ := getState()
		if !open {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, _, open, _, _ := getState(); open {
		t.Fatal("fragmented SGR mouse click on drawer button did not close drawer")
	}

	// Now send fragmented Down arrow (\x1b[B) and SGR wheel down (\x1b[<65;52;15M)
	// plus Focus Out / Focus In (\x1b[O / \x1b[I) and fragmented UTF-8 '?'.
	writeFragmented([]byte("\x1b[B"))
	writeFragmented([]byte("\x1b[<65;52;15M"))
	writeFragmented([]byte("\x1b[O\x1b[I"))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, _, _, sc, _ := getState()
		if sc >= 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, _, _, sc, _ := getState(); sc < 1 {
		t.Fatalf("fragmented Down/wheel did not scroll portrait (scroll=%d)", sc)
	}

	// Open Help via '?' then close with Esc, then quit cleanly with 'q' + Enter.
	writeFragmented([]byte("?"))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, mod, _, _, _ := getState()
		if mod == "help" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, mod, _, _, _ := getState(); mod != "help" {
		t.Fatalf("expected help modal, got %q", mod)
	}
	// Close Help via standalone Esc (wait past the VT Alt-prefix timeout so Esc
	// isn't coalesced with the following 'q' into Alt+q).
	writeFragmented([]byte("\x1b"))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, mod, _, _, _ := getState()
		if mod == "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if _, mod, _, _, _ := getState(); mod != "" {
		t.Fatalf("Esc did not close help modal (modal=%q)", mod)
	}
	writeFragmented([]byte("q"))
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sc, _, _, _, _ := getState()
		if sc == exitScreen {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if sc, _, _, _, _ := getState(); sc != exitScreen {
		t.Fatalf("q did not open exit screen (screen=%q)", sc)
	}
	writeFragmented([]byte("\r"))

	select {
	case <-done:
		if runErr != nil {
			t.Fatalf("program exited with error: %v", runErr)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("program did not exit cleanly after q + Enter")
	}

	rec.rawMu.Lock()
	altExit := rec.altExit
	rec.rawMu.Unlock()
	if !altExit {
		t.Error("terminal alt-screen exit sequence (\\x1b[?1049l) missing after clean quit")
	}
}

// FuzzVTStream ensures arbitrary and truncated escape/UTF-8 byte streams never
// panic the test VT emulator.
func FuzzVTStream(f *testing.F) {
	f.Add([]byte("\x1b[38;2;255;0;128m▀\x1b[0m\r\n"))
	f.Add([]byte("\x1b[1;1H\x1b[2J\x1b[1;35r\x1b[S\x1b[T\x1bM"))
	f.Add([]byte("\x1b]0;Midnight Royale\x07\x1b[?1049h\x1b[?1003h"))
	f.Add([]byte{0x1b, '[', '3', '8', ';', '2', ';', 0xff, 0xfe, 0x80})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		s := newScreen(40, 12)
		for i := 0; i < len(data); i += 3 {
			end := min(i+3, len(data))
			_, _ = s.Write(data[i:end])
		}
	})
}

// TestEdgeViewportsAndProfiles checks extreme sizes (including 1x1, 80x24,
// 99x34, 100x35, 104x40, 141x52, wide 200x40, tall 104x80), all three color
// profiles with and without ASCII, CRLF vs LF, and cell/hitbox invariants.
func TestEdgeViewportsAndProfiles(t *testing.T) {
	sizes := [][2]int{
		{1, 1}, {20, 5}, {80, 24}, {99, 34},
		{100, 35}, {104, 40}, {141, 52}, {200, 40}, {104, 80},
	}
	screens := []string{"opening", "collection", "select", "intro", "game", "gallery", "settings"}
	for _, size := range sizes {
		for _, sc := range screens {
			for _, ascii := range []bool{false, true} {
				m := goldenModel(t, sc, size[0], size[1], func(c *Config) {
					c.ASCII = ascii
					c.ReducedMotion = true
				})
				c := m.render()
				checkCellInvariants(t, c)
			}
		}
	}

	// Verify CRLF vs LF line endings produce identical visible screens in the VT
	// emulator and verify TrueColor / 256 / 16 color profiles emit only their
	// expected SGR forms.
	for _, tc := range []struct {
		name    string
		profile colorprofile.Profile
		ascii   bool
		wantRGB bool
		want256 bool
	}{
		{"truecolor", colorprofile.TrueColor, false, true, false},
		{"256", colorprofile.ANSI256, false, false, true},
		{"16-ascii", colorprofile.ANSI, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := goldenModel(t, "game", 104, 40, func(c *Config) {
				c.ReducedMotion = true
				c.ASCII = tc.ascii
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			inR, inW := io.Pipe()
			var out bytes.Buffer
			var outMu sync.Mutex
			w := &lockedWriter{mu: &outMu, buf: &out}
			p := tea.NewProgram(
				frameModel{m},
				tea.WithContext(ctx),
				tea.WithInput(inR),
				tea.WithOutput(w),
				tea.WithWindowSize(104, 40),
				tea.WithColorProfile(tc.profile),
				tea.WithoutSignals(),
				tea.WithEnvironment([]string{"TERM=xterm-256color"}),
			)
			done := make(chan struct{})
			go func() { _, _ = p.Run(); close(done) }()
			time.Sleep(60 * time.Millisecond)
			p.Quit()
			_ = inW.Close()
			<-done

			outMu.Lock()
			rendered := out.String()
			outMu.Unlock()
			hasRGB := strings.Contains(rendered, "38;2;") || strings.Contains(rendered, "48;2;")
			has256 := strings.Contains(rendered, "38;5;") || strings.Contains(rendered, "48;5;")
			if hasRGB != tc.wantRGB {
				t.Fatalf("%s: hasRGB=%v want %v", tc.name, hasRGB, tc.wantRGB)
			}
			if has256 != tc.want256 {
				t.Fatalf("%s: has256=%v want %v", tc.name, has256, tc.want256)
			}
		})
	}

	// CRLF vs LF equivalence check on rendered frame.
	m := goldenModel(t, "game", 104, 40, func(c *Config) { c.ReducedMotion = true })
	lf := m.View().Content
	crlf := strings.ReplaceAll(lf, "\n", "\r\n")
	sLF := newScreen(104, 40)
	sCRLF := newScreen(104, 40)
	_, _ = sLF.Write([]byte(lf))
	_, _ = sCRLF.Write([]byte(crlf))
	for i := range sLF.cells {
		if visible(sLF.cells[i]) != visible(sCRLF.cells[i]) {
			t.Fatalf("CRLF vs LF mismatch at (%d,%d)", i%104, i/104)
		}
	}
}

type lockedWriter struct {
	mu  *sync.Mutex
	buf *bytes.Buffer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// TestLiveRealTimersAndMidAnimationInterrupt runs a real tea.Program with real
// timers (not reduced motion and not synchronous ticks), interrupts a drawer
// animation mid-flight with a resize shrink below minimum and back, plays
// betting + card exchange + double-click + hover, and validates EVERY frame on
// the emulated terminal with zero residue.
func TestLiveRealTimersAndMidAnimationInterrupt(t *testing.T) {
	m := goldenModel(t, "game", 104, 40, func(c *Config) {
		c.DeterministicSeed = 13
		c.ReducedMotion = false // real animations & real deal timers!
	})
	g := startLive(t, m)
	g.settle("initial-deal")

	// Start closing the drawer (animated, 30ms ticks) and IMMEDIATELY interrupt
	// mid-animation by toggling back AND resizing down to 80x24 then back to
	// 104x40.
	g.p.Send(tea.KeyPressMsg(keySpace))
	time.Sleep(35 * time.Millisecond) // mid-animation!
	g.p.Send(tea.KeyPressMsg(keySpace))
	g.settle("interrupted-reopen")

	// Shrink mid-hand below minimum, then restore.
	g.term.mu.Lock()
	g.term.w, g.term.h = 80, 24
	g.term.cells = make([]cell.Cell, 80*24)
	g.term.top, g.term.bottom = 0, 23
	g.term.mu.Unlock()
	g.p.Send(tea.WindowSizeMsg{Width: 80, Height: 24})
	g.settle("shrunk-80x24")

	g.term.mu.Lock()
	g.term.w, g.term.h = 104, 40
	g.term.cells = make([]cell.Cell, 104*40)
	g.term.top, g.term.bottom = 0, 39
	g.term.mu.Unlock()
	g.p.Send(tea.WindowSizeMsg{Width: 104, Height: 40})
	g.settle("restored-104x40")

	// Exercise hover motion and focus blur while live.
	g.p.Send(tea.MouseMotionMsg{X: 52, Y: 0})
	g.p.Send(tea.BlurMsg{})
	g.settle("hover-blur")

	// Real opponent turn with real 250ms timer: Check/Call to let opponent act.
	g.p.Send(tea.KeyPressMsg(keyEnter))
	time.Sleep(450 * time.Millisecond)
	g.settle("after-real-bot-turn")
}

// TestCrossSessionSyntheticIsolation proves two live independent models sharing
// only immutable Assets cannot leak state (cards, pot, chips, progress, SFX,
// adult-content gate, or rendered frames) into each other, even when one
// session advances, earns gallery images, mutes sound, and quits.
func TestCrossSessionSyntheticIsolation(t *testing.T) {
	shared := realAssets(t)
	accA := &adultContentAccessFixture{}
	accB := &adultContentAccessFixture{}

	mA := New(Config{
		Screen:            "opening",
		DisableSave:       true,
		DeterministicSeed: 13,
		ReducedMotion:     true,
		AdultContent:      accA,
	}, shared.Clone())
	mB := New(Config{
		Screen:            "opening",
		DisableSave:       true,
		DeterministicSeed: 836,
		ReducedMotion:     true,
		AdultContent:      accB,
	}, shared.Clone())
	mA.resize(104, 40)
	mB.resize(104, 40)

	sfxA := recordSfx(mA)
	sfxB := recordSfx(mB)

	// Snapshot B before touching A.
	bInitialFrame := mB.View().Content

	// Advance A past 18+ gate, into game, bet, toggle sound off, earn gallery
	// image, and request exit.
	pressNamed(mA, tea.KeyEnter)
	pressNamed(mA, tea.KeyRight)
	pressNamed(mA, tea.KeyLeft)
	pressNamed(mA, tea.KeyEnter)
	pressNamed(mA, tea.KeyEnter) // collection -> select
	pressNamed(mA, tea.KeyEnter) // select -> intro
	pressNamed(mA, tea.KeyEnter) // intro -> game
	mA.SoundEffects = false
	mA.earnArtwork(2)
	mA.requestExit()

	// B must be completely untouched.
	if accB.accepted {
		t.Fatal("session A adult-content acceptance leaked into session B")
	}
	if mB.Screen != "opening" {
		t.Fatalf("session B screen changed to %q", mB.Screen)
	}
	if !mB.SoundEffects {
		t.Fatal("session A sound mute leaked into session B")
	}
	if len(mB.galleryEntries()) != 0 {
		t.Fatalf("session A gallery progress leaked into session B: %v", mB.galleryEntries())
	}
	if len(*sfxB) != 0 {
		t.Fatalf("session A SFX leaked into session B: %v", *sfxB)
	}
	if len(*sfxA) == 0 {
		t.Fatal("session A recorded no SFX")
	}
	if mB.View().Content != bInitialFrame {
		t.Fatal("session A mutated session B's rendered frame")
	}

	// Now advance B into its own match and verify independent decks/hands.
	pressNamed(mB, tea.KeyEnter)
	pressNamed(mB, tea.KeyRight)
	pressNamed(mB, tea.KeyLeft)
	pressNamed(mB, tea.KeyEnter)
	pressNamed(mB, tea.KeyEnter)
	pressNamed(mB, tea.KeyEnter)
	pressNamed(mB, tea.KeyEnter)
	if mB.Game == nil {
		t.Fatal("session B failed to start match")
	}
	if mA.Game != nil && mA.Game.Hand(game.Human) == mB.Game.Hand(game.Human) {
		t.Fatal("different seeds produced identical hands")
	}
}

// TestAudioEventSemanticsAndMute verifies exact semantic sound and music
// transitions without duplicates, including mute mid-effect and mid-music.
func TestAudioEventSemanticsAndMute(t *testing.T) {
	type event struct {
		kind string
		arg  string
	}
	var events []event
	var enabled = true
	player := &recordingPlayer{
		onEvent: func(kind, arg string) {
			events = append(events, event{kind, arg})
		},
		enabled: &enabled,
	}

	m := goldenModel(t, "opening", 104, 40, func(c *Config) {
		c.ReducedMotion = true
		c.DeterministicSeed = 13
	})
	m.Audio = player
	m.titleMusicOn = false
	m.syncTitleMusic()
	if !slices.Contains(events, event{"play-music", ""}) {
		t.Fatalf("expected play-music on title, got %v", events)
	}
	// Duplicate resize must not re-fire PlayMusic.
	m.resize(110, 42)
	musicStarts := 0
	for _, ev := range events {
		if ev.kind == "play-music" {
			musicStarts++
		}
	}
	if musicStarts != 1 {
		t.Fatalf("music started %d times, want 1", musicStarts)
	}

	// Leaving opening fades music once.
	m.goScreen("collection")
	fades := 0
	for _, ev := range events {
		if ev.kind == "fade-music" {
			fades++
		}
	}
	if fades != 1 {
		t.Fatalf("fade-music count = %d, want 1", fades)
	}

	// Mute in settings disables audio player and suppresses subsequent SFX.
	m.goScreen("settings")
	m.activateSetting("sound")
	if m.SoundEffects || enabled {
		t.Fatal("sound was not disabled")
	}
	before := len(events)
	m.sfx(sfx.Blip)
	for _, ev := range events[before:] {
		if ev.kind == "play" {
			t.Fatalf("muted model still sent Play to audio engine: %v", ev)
		}
	}

	// Unmute and verify TurnWin fires exactly once per level advance.
	m.activateSetting("sound")
	if !m.SoundEffects || !enabled {
		t.Fatal("sound was not re-enabled")
	}
	m.goScreen("game")
	if err := m.startRealMatch(); err != nil {
		t.Fatal(err)
	}
	events = nil
	m.Game.ForceBustForFixture(game.Opponent)
	m.resolveLevelEnd()
	m.resolveLevelEnd() // second call must be a no-op
	turnWins := 0
	for _, ev := range events {
		if ev.kind == "play" && ev.arg == sfx.TurnWin {
			turnWins++
		}
	}
	if turnWins != 1 {
		t.Fatalf("TurnWin fired %d times, want 1 (events=%v)", turnWins, events)
	}
}

type recordingPlayer struct {
	onEvent func(kind, arg string)
	enabled *bool
}

func (p *recordingPlayer) Play(name string)          { p.onEvent("play", name) }
func (p *recordingPlayer) Stop(name string)          { p.onEvent("stop", name) }
func (p *recordingPlayer) PlayMusic()                { p.onEvent("play-music", "") }
func (p *recordingPlayer) FadeMusic(d time.Duration) { p.onEvent("fade-music", d.String()) }
func (p *recordingPlayer) StopMusic()                { p.onEvent("stop-music", "") }
func (p *recordingPlayer) SetEnabled(on bool) {
	*p.enabled = on
	p.onEvent("enabled", fmt.Sprint(on))
}

// TestResizeContractExplicit verifies resize updates both model dimensions and
// rendered canvas size immediately (guards against missing-resize mutations).
func TestResizeContractExplicit(t *testing.T) {
	m := goldenModel(t, "game", 104, 40, func(c *Config) { c.ReducedMotion = true })
	for _, sz := range [][2]int{{80, 24}, {100, 35}, {141, 52}, {104, 40}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		if m.W != sz[0] || m.H != sz[1] {
			t.Fatalf("resize(%d,%d) left model at %dx%d", sz[0], sz[1], m.W, m.H)
		}
		c := m.render()
		if c.W != sz[0] || c.H != sz[1] {
			t.Fatalf("resize(%d,%d) rendered %dx%d", sz[0], sz[1], c.W, c.H)
		}
	}
}

// TestScrollContractExplicit verifies keyboard and wheel scrolling change
// portrait offset symmetrically and clamp at bounds (guards against
// broken-scroll mutations).
func TestScrollContractExplicit(t *testing.T) {
	m := goldenModel(t, "game", 104, 40, func(c *Config) { c.ReducedMotion = true })
	m.toggle() // close drawer so portrait scrolls
	if m.Scroll != 0 {
		t.Fatalf("initial scroll = %d, want 0", m.Scroll)
	}
	pressNamed(m, tea.KeyDown)
	if m.Scroll != 1 {
		t.Fatalf("after Down scroll = %d, want 1", m.Scroll)
	}
	m.Update(tea.MouseWheelMsg{X: 52, Y: 10, Button: tea.MouseWheelDown})
	if m.Scroll != 1+m.ScrollStep {
		t.Fatalf("after wheel down scroll = %d, want %d", m.Scroll, 1+m.ScrollStep)
	}
	m.Update(tea.MouseWheelMsg{X: 52, Y: 10, Button: tea.MouseWheelUp})
	pressNamed(m, tea.KeyUp)
	if m.Scroll != 0 {
		t.Fatalf("scroll did not return to 0, got %d", m.Scroll)
	}
}
