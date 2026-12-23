package introanim

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
)

func renderPlain(r *Renderer, w, h int, t float64, opts Options) string {
	cells := make([]cell.Cell, w*h)
	for i := range cells {
		cells[i] = cell.Cell{Rune: ' ', BG: night}
	}
	r.RenderInto(cells, w, h, t, opts)
	var b strings.Builder
	for y := range h {
		if y > 0 {
			b.WriteByte('\n')
		}
		for x := range w {
			rn := cells[y*w+x].Rune
			if rn == 0 {
				rn = ' '
			}
			b.WriteRune(rn)
		}
	}
	return b.String()
}

func TestOpeningFitsAndSettlesAcrossAllRequiredSizes(t *testing.T) {
	var r Renderer
	for _, size := range [][2]int{{100, 35}, {104, 40}, {111, 41}, {128, 42}, {160, 54}, {180, 60}} {
		w, h := size[0], size[1]
		for _, seconds := range []float64{0, 1.0, 1.7, 2.5, 2.9, 3.4, SettledTime, 8.1, 180.5} {
			view := renderPlain(&r, w, h, seconds, Options{ButtonFocused: true})
			lines := strings.Split(view, "\n")
			if len(lines) != h {
				t.Fatalf("%dx%d @ %.1fs: got %d rows, want %d", w, h, seconds, len(lines), h)
			}
			for y, line := range lines {
				if n := ansi.StringWidth(line); n != w {
					t.Fatalf("%dx%d row %d @ %.1fs has width %d, want %d", w, h, y, seconds, n, w)
				}
			}
			layout := ComputeLayout(w, h, seconds)
			if seconds >= 3.4 {
				// Gold rounded frame must enclose both the button and signature without clipping
				// or colliding with the bottom F1: Help row (h-1).
				if layout.PanelBottom >= h-1 {
					t.Fatalf("%dx%d: panel bottom row %d collides with F1: Help row %d", w, h, layout.PanelBottom, h-1)
				}
				if layout.PanelLeft < 0 || layout.PanelRight >= w {
					t.Fatalf("%dx%d: panel horizontal bounds [%d,%d] out of range", w, h, layout.PanelLeft, layout.PanelRight)
				}
				a, b := strings.Index(view, "╭"), strings.Index(view, "╯")
				if a < 0 || b < a || !strings.Contains(view[a:b], "E N T E R") || !strings.Contains(view[a:b], "0xNorin.app") {
					t.Fatalf("prompt outside gold frame at %dx%d", w, h)
				}
			}
			if strings.Contains(view, "0xNorin.app") != (seconds > 2.8) {
				t.Fatalf("unexpected visibility of 0xNorin.app at %dx%d %.1fs", w, h, seconds)
			}
			if strings.Contains(view, "E N T E R   T H E   N I G H T") != (seconds >= 3.4) {
				t.Fatalf("unexpected visibility of button label at %dx%d %.1fs", w, h, seconds)
			}
		}
	}
}

func TestASCIIAndFocusRendering(t *testing.T) {
	var r Renderer
	asciiView := renderPlain(&r, 104, 40, SettledTime, Options{ASCII: true, ButtonFocused: true})
	if strings.ContainsAny(asciiView, "╭╮╰╯›‹░▒▓") {
		t.Fatalf("ASCII mode emitted Unicode prompt chrome")
	}
	if !strings.Contains(asciiView, "+--") || !strings.Contains(asciiView, "E N T E R   T H E   N I G H T") || !strings.Contains(asciiView, "0xNorin.app") {
		t.Fatalf("ASCII mode missing border, button, or signature")
	}

	// Unfocused button must differ visibly from focused button while keeping same layout.
	cFocused, l1 := r.Frame(104, 40, SettledTime, Options{ButtonFocused: true})
	cFocusedCopy := append([]cell.Cell(nil), cFocused...)
	cUnfocused, l2 := r.Frame(104, 40, SettledTime, Options{ButtonFocused: false})
	if l1 != l2 {
		t.Fatalf("focus change altered layout: %+v vs %+v", l1, l2)
	}
	btnCellIdx := l1.ButtonY*104 + l1.ButtonX + 2
	if cFocusedCopy[btnCellIdx].BG == cUnfocused[btnCellIdx].BG {
		t.Fatalf("focused and unfocused button share identical background color %v", cFocusedCopy[btnCellIdx].BG)
	}
}

func TestAnimationPhasesProduceDistinctFrames(t *testing.T) {
	var r Renderer
	snap := func(sec float64) []cell.Cell {
		c, _ := r.Frame(104, 40, sec, Options{ButtonFocused: true})
		return append([]cell.Cell(nil), c...)
	}
	phases := []float64{0.0, 0.8, 1.4, 2.2, 3.0, 3.5, 4.2}
	prev := snap(phases[0])
	for _, sec := range phases[1:] {
		cur := snap(sec)
		same := true
		for i := range cur {
			if cur[i] != prev[i] {
				same = false
				break
			}
		}
		if same {
			t.Fatalf("frame at %.1fs was identical to previous phase", sec)
		}
		prev = cur
	}
}

func BenchmarkRenderFrame(b *testing.B) {
	var r Renderer
	dst := make([]cell.Cell, 128*42)
	opts := Options{ButtonFocused: true}
	// Warm reusable scratch buffers once.
	r.RenderInto(dst, 128, 42, SettledTime, opts)
	b.ResetTimer()
	b.ReportAllocs()
	for i := range b.N {
		r.RenderInto(dst, 128, 42, SettledTime+float64(i%300)/30.0, opts)
	}
}
