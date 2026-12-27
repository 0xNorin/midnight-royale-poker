package directterm

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"

	"midnight-royale/internal/cell"
)

func TestEncoderDiffAndZeroAlloc(t *testing.T) {
	enc := NewEncoder(colorprofile.TrueColor)
	w, h := 96, 40
	f1 := DirectFrame{W: w, H: h, Cells: make([]cell.Cell, w*h)}
	for i := range f1.Cells {
		f1.Cells[i] = cell.Cell{Rune: '▀', FG: cell.RGB(30, 80, 120), BG: cell.RGB(20, 60, 100)}
	}
	buf := make([]byte, 0, 128<<10)
	out1 := enc.Encode(buf, f1)
	if len(out1) == 0 || !bytes.Contains(out1, []byte("\x1b[?2026h")) || !bytes.Contains(out1, []byte("\x1b[?2026l")) {
		t.Fatalf("expected BSU/ESU initial frame, got %d B", len(out1))
	}

	// Identical frame must emit 0 bytes!
	outSame := enc.Encode(buf, f1)
	if len(outSame) != 0 {
		t.Fatalf("identical frame emitted %d bytes, want 0", len(outSame))
	}

	// Single-cell update must emit minimal diff with 0 heap allocations!
	f2 := DirectFrame{W: w, H: h, Cells: append([]cell.Cell(nil), f1.Cells...)}
	allocs := testing.AllocsPerRun(100, func() {
		f2.Cells[5*w+10].FG = cell.RGB(250, 210, 120)
		_ = enc.Encode(buf, f2)
		f2.Cells[5*w+10].FG = cell.RGB(30, 80, 120)
		_ = enc.Encode(buf, f2)
	})
	if allocs != 0 {
		t.Fatalf("steady-state Encode allocated %.1f/op, want 0", allocs)
	}
}

func TestEncoderDECSTBMScrollSavings(t *testing.T) {
	enc := NewEncoder(colorprofile.TrueColor)
	w, h := 96, 30
	makeFrame := func(scroll int) DirectFrame {
		cells := make([]cell.Cell, w*h)
		for y := range h {
			for x := range w {
				if y < 2 || y > 27 {
					cells[y*w+x] = cell.Cell{Rune: ' ', BG: cell.RGB(13, 16, 28)}
					continue
				}
				r := byte((y + scroll) * 3)
				g := byte((x * 2) & 255)
				b := byte(100)
				cells[y*w+x] = cell.Cell{Rune: '▀', FG: cell.RGB(r, g, b), BG: cell.RGB(r+1, g, b)}
			}
		}
		return DirectFrame{
			W: w, H: h, Cells: cells,
			ScrollValid: true, ScrollTop0: 2, ScrollBot0: 27, ScrollOff: scroll,
		}
	}
	buf := make([]byte, 0, 128<<10)
	_ = enc.Encode(buf, makeFrame(0))
	scrollBytes := enc.Encode(buf, makeFrame(3))
	if !bytes.Contains(scrollBytes, []byte("\x1b[3;28r\x1b[3S\x1b[r")) {
		t.Fatalf("expected hardware DECSTBM scroll sequence in %q", string(scrollBytes[:min(64, len(scrollBytes))]))
	}
	encNoSTBM := NewEncoder(colorprofile.TrueColor)
	encNoSTBM.UseSTBM = false
	_ = encNoSTBM.Encode(buf, makeFrame(0))
	noScrollBytes := encNoSTBM.Encode(buf, makeFrame(3))
	if len(scrollBytes)*5 >= len(noScrollBytes) {
		t.Fatalf("DECSTBM scroll (%d B) did not save >80%% vs diff redraw (%d B)", len(scrollBytes), len(noScrollBytes))
	}
	t.Logf("DECSTBM scroll=%d B vs diff-redraw=%d B (saving=%.1f%%)",
		len(scrollBytes), len(noScrollBytes), 100.0*(1.0-float64(len(scrollBytes))/float64(len(noScrollBytes))))
}

func TestEncoderFallbackANSIRawModePositioning(t *testing.T) {
	enc := NewEncoder(colorprofile.TrueColor)
	link := "\x1b]8;;https://0xnorin.app/\x1b\\https://0xnorin.app/\x1b]8;;\x1b\\"
	f := DirectFrame{
		W:            80,
		H:            3,
		FallbackANSI: "ROW0\n" + link + "\nROW2",
	}
	out := string(enc.Encode(make([]byte, 0, 1024), f))
	if strings.Contains(out, "\n") {
		t.Fatalf("FallbackANSI emitted raw LF in raw TTY mode: %q", out)
	}
	for _, want := range []string{"\x1b[1;1H\x1b[0mROW0", "\x1b[2;1H\x1b[0m" + link, "\x1b[3;1H\x1b[0mROW2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing expected explicit row move %q in %q", want, out)
		}
	}
}

func TestTranslateUVEvents(t *testing.T) {
	var dec uv.EventDecoder
	// SGR mouse wheel down at (10, 5) 1-based -> (9, 4) 0-based
	n, ev := dec.Decode([]byte("\x1b[<65;10;5M"))
	if n == 0 {
		t.Fatal("failed to decode SGR wheel")
	}
	msgs := translateUVEvents(ev, nil)
	if len(msgs) != 1 {
		t.Fatalf("got %d msgs, want 1", len(msgs))
	}
	wm, ok := msgs[0].(tea.MouseWheelMsg)
	if !ok || wm.X != 9 || wm.Y != 4 || wm.Button != tea.MouseWheelDown {
		t.Fatalf("bad wheel translation: %#v", msgs[0])
	}

	// MultiEvent + KeyReleaseEvent flattening
	multi := uv.MultiEvent{
		uv.KeyPressEvent{Code: 'a', Text: "a"},
		uv.KeyReleaseEvent{Code: 'a', Text: "a"},
	}
	flat := translateUVEvents(multi, nil)
	if len(flat) != 2 {
		t.Fatalf("MultiEvent flattened to %d msgs, want 2", len(flat))
	}
	if _, ok := flat[0].(tea.KeyPressMsg); !ok {
		t.Fatalf("flat[0] = %T, want KeyPressMsg", flat[0])
	}
	if _, ok := flat[1].(tea.KeyReleaseMsg); !ok {
		t.Fatalf("flat[1] = %T, want KeyReleaseMsg", flat[1])
	}
}

type stubDirectModel struct {
	text   string
	events []string
	w, h   int
}

func (m *stubDirectModel) Init() tea.Cmd { return nil }
func (m *stubDirectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = v.Width, v.Height
	case tea.KeyPressMsg:
		k := v.String()
		if k == "q" {
			return m, tea.Quit
		}
		m.text = k
		m.events = append(m.events, "key:"+k)
	case tea.MouseClickMsg:
		m.events = append(m.events, "click")
	case tea.PasteMsg:
		m.events = append(m.events, "paste:"+v.Content)
	}
	return m, nil
}
func (m *stubDirectModel) View() tea.View { return tea.NewView(m.text) }
func (m *stubDirectModel) RenderDirect() (DirectFrame, func()) {
	cells := make([]cell.Cell, max(1, m.w*m.h))
	for i := range cells {
		cells[i] = cell.Cell{Rune: ' '}
	}
	for i, r := range m.text {
		if i < len(cells) {
			cells[i] = cell.Cell{Rune: r, FG: cell.RGB(255, 220, 120)}
		}
	}
	return DirectFrame{W: m.w, H: m.h, Cells: cells, AltScreen: true, MouseMotion: true, Title: "Test"}, nil
}

func TestProgramRunLifecycle(t *testing.T) {
	in := strings.NewReader("aq")
	var out bytes.Buffer
	m := &stubDirectModel{text: "init"}
	p := NewProgram(m, WithInput(in), WithOutput(&out), WithWindowSize(40, 10))
	finalModel, err := p.Run()
	if err != nil {
		t.Fatalf("Program.Run: %v", err)
	}
	if finalModel.(*stubDirectModel).text != "a" {
		t.Fatalf("expected text='a', got %q", finalModel.(*stubDirectModel).text)
	}
	s := out.String()
	for _, want := range []string{"\x1b[?1049h", "\x1b[?7l", "\x1b[?7h", "\x1b[?1049l"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing terminal lifecycle sequence %q", want)
		}
	}
}

func TestProgramSplitEscapeAndSGRMouseSequences(t *testing.T) {
	pr, pw := io.Pipe()
	var out bytes.Buffer
	m := &stubDirectModel{text: "init"}
	p := NewProgram(m, WithInput(pr), WithOutput(&out), WithWindowSize(104, 40))

	done := make(chan error, 1)
	go func() {
		_, err := p.Run()
		done <- err
	}()

	writeChunk := func(s string, pause time.Duration) {
		_, _ = pw.Write([]byte(s))
		if pause > 0 {
			time.Sleep(pause)
		}
	}

	// 1. Standalone Esc (must fire after 50ms timeout)
	writeChunk("\x1b", 80*time.Millisecond)
	// 2. Split Down-arrow CSI sequence across two writes (within 10ms)
	writeChunk("\x1b", 10*time.Millisecond)
	writeChunk("[B", 20*time.Millisecond)
	// 3. Split SGR mouse click across two writes (within 10ms)
	writeChunk("\x1b[<0;20", 10*time.Millisecond)
	writeChunk(";45M", 20*time.Millisecond)
	// 4. Bracketed paste split across two writes
	writeChunk("\x1b[200~hel", 10*time.Millisecond)
	writeChunk("lo\x1b[201~", 20*time.Millisecond)
	// 5. Quit cleanly
	writeChunk("q", 0)
	_ = pw.Close()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Program.Run: %v", err)
		}
	case <-time.After(3 * time.Second):
		p.Quit()
		t.Fatal("Program.Run timed out")
	}

	want := []string{"key:esc", "key:down", "click", "paste:hello"}
	if strings.Join(m.events, ",") != strings.Join(want, ",") {
		t.Fatalf("split-sequence events = %v, want %v", m.events, want)
	}
}
