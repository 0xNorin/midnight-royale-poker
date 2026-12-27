package ui

// These tests run the real program against a small terminal emulator: what a
// player sees over the wire must equal the frame that was drawn, and it must not
// take more bytes than the budget below. Over SSH those bytes are the wait.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"midnight-royale/internal/cell"
)

// screen is a terminal that understands exactly what the renderer sends and
// reports anything else.
type screen struct {
	mu          sync.Mutex
	w, h        int
	cells       []cell.Cell
	pen         cell.Cell
	x, y        int
	top, bottom int
	last        rune
	pending     []byte
	bytes       int
	unknown     []string
}

func newScreen(w, h int) *screen {
	return &screen{w: w, h: h, cells: make([]cell.Cell, w*h), bottom: h - 1}
}

func (s *screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bytes += len(p)
	s.pending = append(s.pending, p...)
	for len(s.pending) > 0 {
		n := s.step(s.pending)
		if n == 0 {
			break // incomplete sequence
		}
		s.pending = s.pending[n:]
	}
	return len(p), nil
}

func (s *screen) blank() cell.Cell { return cell.Cell{Rune: ' ', BG: s.pen.BG} }

func (s *screen) clear(from, to int) {
	for i := max(0, from); i < min(to, len(s.cells)); i++ {
		s.cells[i] = s.blank()
	}
}

// scroll moves rows top..bottom up by n (down if n is negative).
func (s *screen) scroll(top, bottom, n int) {
	top = max(0, min(top, s.h-1))
	bottom = max(0, min(bottom, s.h-1))
	if top > bottom {
		return
	}
	limit := bottom - top + 1
	if n > limit {
		n = limit
	} else if n < -limit {
		n = -limit
	}
	for ; n > 0; n-- {
		copy(s.cells[top*s.w:], s.cells[(top+1)*s.w:(bottom+1)*s.w])
		s.clear(bottom*s.w, (bottom+1)*s.w)
	}
	for ; n < 0; n++ {
		copy(s.cells[(top+1)*s.w:(bottom+1)*s.w], s.cells[top*s.w:bottom*s.w])
		s.clear(top*s.w, (top+1)*s.w)
	}
}

func (s *screen) print(r rune) {
	if s.x >= s.w {
		s.x = 0
		s.lineFeed()
	}
	c := s.pen
	c.Rune = r
	s.cells[s.y*s.w+s.x] = c
	s.x++
	s.last = r
}

func (s *screen) lineFeed() {
	if s.y == s.bottom {
		s.scroll(s.top, s.bottom, 1)
	} else if s.y < s.h-1 {
		s.y++
	}
}

func (s *screen) step(p []byte) int {
	switch b := p[0]; {
	case b == '\r':
		s.x = 0
	case b == '\n':
		// Bubble Tea enables newline mapping for pipe input only on Unix.
		if runtime.GOOS != "windows" {
			s.x = 0
		} else {
			s.x = min(s.x, s.w-1)
		}
		s.lineFeed()
	case b == '\b':
		s.x = max(0, min(s.x, s.w-1)-1)
	case b == '\t':
		s.x = min(s.w-1, (s.x/8+1)*8)
	case b == 0x1b:
		return s.escape(p)
	case b < 0x20:
		s.unknown = append(s.unknown, strconv.Quote(string(p[:1])))
	default:
		if !utf8.FullRune(p) {
			return 0
		}
		r, n := utf8.DecodeRune(p)
		s.print(r)
		return n
	}
	return 1
}

func (s *screen) escape(p []byte) int {
	if len(p) < 2 {
		return 0
	}
	switch p[1] {
	case 'M':
		if s.y == s.top {
			s.scroll(s.top, s.bottom, -1)
		} else {
			s.y = max(0, s.y-1)
		}
		return 2
	case ']', 'P': // window title, terminal queries
		end := bytes.IndexAny(p, "\a\\")
		return end + 1
	case '[':
	default:
		return 2
	}
	end := 2
	for end < len(p) && (p[end] < 0x40 || p[end] > 0x7e) {
		end++
	}
	if end == len(p) {
		return 0
	}
	params, final := string(p[2:end]), p[end]
	n := func(i, missing int) int {
		f := strings.Split(params, ";")
		if i < len(f) {
			if v, err := strconv.Atoi(f[i]); err == nil && v > 0 {
				return v
			}
		}
		return missing
	}
	at := func() int { return s.y*s.w + min(s.x, s.w-1) }
	private := params != "" && strings.ContainsAny(params[:1], "?><=")
	switch {
	case private || strings.HasSuffix(params, "$") || final == 'c' || final == 'n' || final == 't' || final == 'W':
	case final == 'm':
		// Decode the style by letting it colour one character.
		one, err := cell.Append(nil, cell.Style(s.pen.FG, s.pen.BG, s.pen.Attr)+string(p[:end+1])+"x")
		if err != nil {
			s.unknown = append(s.unknown, strconv.Quote(string(p[:end+1])))
			break
		}
		s.pen = one[0]
	case final == 'H' || final == 'f':
		s.y, s.x = min(s.h, n(0, 1))-1, min(s.w, n(1, 1))-1
	case final == 'A':
		s.y = max(0, s.y-n(0, 1))
	case final == 'B':
		s.y = min(s.h-1, s.y+n(0, 1))
	case final == 'C':
		s.x = min(s.w-1, s.x+n(0, 1))
	case final == 'D':
		s.x = max(0, min(s.x, s.w-1)-n(0, 1))
	case final == 'G' || final == '`':
		s.x = min(s.w, n(0, 1)) - 1
	case final == 'd':
		s.y = min(s.h, n(0, 1)) - 1
	case final == 'I':
		for range n(0, 1) {
			s.x = min(s.w-1, (s.x/8+1)*8)
		}
	case final == 'Z':
		for range n(0, 1) {
			s.x = max(0, (s.x-1)/8*8)
		}
	case final == 'J' && n(0, 0) == 0:
		s.clear(at(), len(s.cells))
	case final == 'J':
		s.clear(0, len(s.cells))
	case final == 'K' && n(0, 0) == 0:
		s.clear(at(), (s.y+1)*s.w)
	case final == 'K' && n(0, 0) == 1:
		s.clear(s.y*s.w, at()+1)
	case final == 'K':
		s.clear(s.y*s.w, (s.y+1)*s.w)
	case final == 'X':
		s.clear(at(), min(at()+n(0, 1), (s.y+1)*s.w))
	case final == 'P': // delete characters: the rest of the row moves left
		row := s.cells[s.y*s.w : (s.y+1)*s.w]
		x := min(s.x, s.w-1)
		count := min(n(0, 1), s.w-x)
		copy(row[x:], row[x+count:])
		s.clear((s.y+1)*s.w-count, (s.y+1)*s.w)
	case final == '@': // insert characters: the rest of the row moves right
		row := s.cells[s.y*s.w : (s.y+1)*s.w]
		x := min(s.x, s.w-1)
		count := min(n(0, 1), s.w-x)
		copy(row[x+count:], row[x:])
		s.clear(s.y*s.w+x, s.y*s.w+x+count)
	case final == 'b':
		for range min(n(0, 1), s.w*s.h) {
			s.print(s.last)
		}
	case final == 'r':
		top := min(s.h, n(0, 1)) - 1
		bottom := min(s.h, n(1, s.h)) - 1
		if top < bottom {
			s.top, s.bottom = top, bottom
		} else {
			s.top, s.bottom = 0, max(0, s.h-1)
		}
		s.x, s.y = 0, 0
	case final == 'S':
		s.scroll(s.top, s.bottom, n(0, 1))
	case final == 'T':
		s.scroll(s.top, s.bottom, -n(0, 1))
	case final == 'L':
		s.scroll(s.y, s.bottom, -min(n(0, 1), s.bottom-s.y+1))
	case final == 'M':
		s.scroll(s.y, s.bottom, min(n(0, 1), s.bottom-s.y+1))
	default:
		s.unknown = append(s.unknown, strconv.Quote(string(p[:end+1])))
	}
	return end + 1
}

// visible reduces a cell to what the eye can tell apart.
func visible(c cell.Cell) cell.Cell {
	if c.Rune == '\u00a0' || c.Rune == 0 {
		c.Rune = ' '
	}
	if c.Rune == ' ' && c.Attr&(cell.Underline|cell.Reverse|cell.Strike) == 0 {
		c.FG, c.Attr = 0, 0
	}
	return c
}

// liveGame runs the model in a real Bubble Tea program on an emulated terminal.
type liveGame struct {
	t    testing.TB
	m    *Model
	p    *tea.Program
	term *screen
	done chan struct{}
}

// frameModel renders on demand from inside the update loop, where reading the
// model is safe.
type frameModel struct{ *Model }
type frameRequest chan *Canvas

func (f frameModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if r, ok := msg.(frameRequest); ok {
		r <- f.render()
		return f, nil
	}
	_, cmd := f.Model.Update(msg)
	return f, cmd
}

func startLive(t testing.TB, m *Model) *liveGame {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	g := &liveGame{t: t, m: m, term: newScreen(m.W, m.H)}
	in, typing := io.Pipe()
	g.p = tea.NewProgram(frameModel{m}, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(g.term),
		tea.WithWindowSize(m.W, m.H), tea.WithColorProfile(colorprofile.TrueColor), tea.WithoutSignals(),
		tea.WithEnvironment([]string{"TERM=xterm-256color", "COLORTERM=truecolor"}))
	g.done = make(chan struct{})
	go func() { g.p.Run(); close(g.done) }()
	t.Cleanup(func() { g.p.Kill(); typing.Close(); <-g.done; cancel() })
	return g
}

// settle waits until the terminal shows the current frame and nothing more
// arrives, then returns the number of bytes received so far.
func (g *liveGame) settle(step string) int {
	g.t.Helper()
	quiet, last, wrong := 0, -1, "nothing was drawn"
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
		request := make(frameRequest, 1)
		g.p.Send(request)
		var want *Canvas
		select {
		case want = <-request:
		case <-g.done:
			g.t.Fatalf("%s: program stopped before rendering", step)
		case <-time.After(time.Second):
			g.t.Fatalf("%s: frame request timed out", step)
		}
		g.term.mu.Lock()
		n := g.term.bytes
		wrong = ""
		for i, c := range want.Cells {
			if got := visible(g.term.cells[i]); got != visible(c) {
				wrong = fmt.Sprintf("row %d column %d shows %+v, want %+v", i/want.W, i%want.W, got, visible(c))
				break
			}
		}
		unknown := g.term.unknown
		g.term.mu.Unlock()
		if len(unknown) > 0 {
			g.t.Fatalf("%s: the terminal emulator does not know %v", step, unknown)
		}
		if n != last || wrong != "" {
			quiet, last = 0, n
		} else if quiet++; quiet == 10 {
			return n
		}
	}
	g.t.Fatalf("%s: the terminal does not show the frame: %s", step, wrong)
	return 0
}

var (
	keyEnter = tea.Key{Code: tea.KeyEnter}
	keyRight = tea.Key{Code: tea.KeyRight}
	keyDown  = tea.Key{Code: tea.KeyDown}
	keyUp    = tea.Key{Code: tea.KeyUp}
	keySpace = tea.Key{Code: tea.KeySpace, Text: " "}
	keyP     = tea.Key{Code: 'p', Text: "p"}
)

// TestWireBudget walks from the title to the table. The budgets are what each
// step costs today plus about a tenth; raise one only for a visible reason.
func TestWireBudget(t *testing.T) {
	t.Parallel()
	g := startLive(t, goldenModel(t, "opening", 104, 40, func(c *Config) { c.ReducedMotion = true }))
	total, before := 0, 0
	for _, step := range []struct {
		name   string
		key    tea.Key
		budget int
	}{
		{"title", tea.Key{}, 50_000},
		{"collection", keyEnter, 96_000},
		{"next collection", keyRight, 99_000},
		{"select", keyEnter, 52_000},
		{"next character", keyRight, 3_000},
		{"next page", tea.Key{Code: tea.KeyPgDown}, 48_000},
		{"intro", keyEnter, 110_000},
		{"game", keyEnter, 22_000},
		{"move focus", keyRight, 250},
		{"hide cards", keySpace, 56_000},
		{"scroll one row", keyDown, 4_600},
		{"scroll another row", keyDown, 4_600},
		{"scroll back", keyUp, 4_600},
		{"pause", keyP, 3_500},
	} {
		if step.key != (tea.Key{}) {
			g.p.Send(tea.KeyPressMsg(step.key))
		}
		n := g.settle(step.name)
		cost := n - before
		before, total = n, total+cost
		t.Logf("%-20s %7d bytes", step.name, cost)
		// Bubble Tea disables row scrolling on Windows. Bound the
		// full repaint separately without weakening the Unix SSH limit.
		if runtime.GOOS == "windows" && strings.HasPrefix(step.name, "scroll ") {
			step.budget = 140_000
		}
		if cost > step.budget {
			t.Errorf("%s costs %d bytes on the wire, budget %d", step.name, cost, step.budget)
		}
	}
	t.Logf("%-20s %7d bytes", "total", total)
}

// TestTerminalShowsEveryFrame scrolls and animates in every direction and size,
// where the renderer moves rows instead of repainting them.
func TestTerminalShowsEveryFrame(t *testing.T) {
	for _, size := range [][2]int{{100, 35}, {104, 40}, {141, 52}} {
		t.Run(strconv.Itoa(size[0])+"x"+strconv.Itoa(size[1]), func(t *testing.T) {
			t.Parallel()
			m := goldenModel(t, "game", size[0], size[1], nil)
			g := startLive(t, m)
			g.settle("start")
			for i, key := range []tea.Key{
				keyDown, keySpace, keyDown, keyDown, keyDown, {Code: tea.KeyPgDown}, keyUp, {Code: tea.KeyEnd}, keyUp,
				{Code: tea.KeyPgUp}, {Code: tea.KeyHome}, keyDown, keySpace, keySpace, keyP, {Code: tea.KeyEscape}, {Code: tea.KeyF1}, {Code: tea.KeyEscape},
			} {
				g.p.Send(tea.KeyPressMsg(key))
				g.settle("key " + strconv.Itoa(i) + " " + key.String())
			}
			// A burst, as from a wheel: frames are skipped, the end must be right.
			for range 12 {
				g.p.Send(tea.MouseWheelMsg{X: 50, Y: 10, Button: tea.MouseWheelDown})
			}
			g.settle("wheel")
		})
	}
}

// Count a whole drawer animation, including intermediate frames. The timer
// and renderer may coalesce ticks, so report the cost instead of pinning it.
func TestAnimatedDrawerWire(t *testing.T) {
	m := goldenModel(t, "game", 104, 40, nil)
	m.skipDealReveal()
	g := startLive(t, m)
	before := g.settle("deal")
	for _, step := range []string{"close", "open"} {
		g.p.Send(tea.KeyPressMsg(keySpace))
		after := g.settle(step)
		if after == before {
			t.Fatal("no animation output", step)
		}
		t.Logf("animated %s: %d bytes", step, after-before)
		before = after
	}
}
