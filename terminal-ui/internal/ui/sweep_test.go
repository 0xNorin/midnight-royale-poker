package ui

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"midnight-royale/internal/cell"
)

// Compare every visible portrait cell with the original decoded row, not
// another render. Check the top, a page down and the bottom.
func TestSceneViewports(t *testing.T) {
	if os.Getenv("MR_DEEP") == "" {
		t.Skip("make deep")
	}
	count := 0
	for _, ch := range ShippedCharacters() {
		m := goldenModel(t, "game", 100, 35, func(c *Config) {
			c.Character = ch.ID
			c.Collection = string(ch.Collection)
			c.ReducedMotion = true
		})
		keyCmd(m, keySpace)
		for stage := 1; stage <= 5; stage++ {
			m.Stage = stage
			a := m.Assets.Art[artKey(ch.ID, stage)]
			if err := a.Load(); err != nil {
				t.Fatal(err)
			}
			count++
			for _, size := range [][2]int{{100, 35}, {101, 36}, {104, 40}, {141, 52}, {192, 80}} {
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				for _, key := range []rune{tea.KeyHome, tea.KeyPgDown, tea.KeyEnd} {
					pressNamed(m, key)
					frame := m.render()
					var row [96]cell.Cell
					for y := 0; y < min(72-m.Scroll, m.H-3); y++ {
						a.Row(row[:], y+m.Scroll)
						x := (m.W - 96) / 2
						if !slices.Equal(frame.row(y + 2)[x:x+96], row[:]) {
							t.Fatalf("%s stage %d %v scroll %d row %d", ch.ID, stage, size, m.Scroll, y)
						}
					}
				}
			}
		}
	}
	if count != 180 {
		t.Fatal(count)
	}
}

func checkViewport(t *testing.T, m *Model) {
	t.Helper()
	c := m.render()
	for _, h := range c.Hits {
		if h.X < 0 || h.Y < 0 || h.W < 1 || h.H < 1 || h.X+h.W > m.W || h.Y+h.H > m.H {
			t.Fatalf("%dx%d %s/%s invalid hit %+v", m.W, m.H, m.Screen, m.Modal, h)
		}
	}
	rows := 0
	for line := range strings.SplitSeq(c.String(), "\n") {
		if ansi.StringWidth(line) != m.W {
			t.Fatalf("%s row %d width != %d", m.Screen, rows, m.W)
		}
		rows++
	}
	if rows != m.H {
		t.Fatal("wrong height", rows, m.H)
	}
}

func TestResizeSweep(t *testing.T) {
	if os.Getenv("MR_DEEP") == "" {
		t.Skip("make deep")
	}
	for _, screen := range []string{"opening", "collection", "select", "intro", "game", "gallery", "settings", "help", "pause"} {
		for _, ascii := range []bool{false, true} {
			m := goldenModel(t, screen, 100, 35, func(c *Config) { c.ASCII = ascii })
			for w := 100; w <= 180; w++ {
				for h := 35; h <= 80; h++ {
					m.Update(tea.WindowSizeMsg{Width: w, Height: h})
					checkViewport(t, m)
				}
			}
		}
	}
}

func FuzzInput(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	f.Add([]byte{9, 2, 1, 0, 4, 4, 5, 7, 8, 6, 9, 9, 9})
	keys := []tea.Key{keySpace, keyEnter, keyP, keyDown, keyRight, keyUp, {Code: tea.KeyF1}, {Code: tea.KeyEscape}, {Code: tea.KeyTab}}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64 {
			return
		}
		m := goldenModel(t, "game", 100, 35, func(c *Config) { c.ReducedMotion = true })
		for i, v := range data {
			x, y := int(v), int(data[(i+1)%len(data)])
			switch k := x % 12; k {
			case 9:
				m.Update(tea.WindowSizeMsg{Width: 1 + y%180, Height: 1 + x%80})
			case 10:
				m.Update(tea.MouseClickMsg{X: x % 128, Y: y % 80, Button: tea.MouseLeft})
			case 11:
				m.Update(tea.MouseWheelMsg{X: x % 128, Y: y % 80, Button: tea.MouseWheelDown})
			default:
				keyCmd(m, keys[k])
			}
			if m.Game != nil {
				assertMatchSane(t, m)
			}
		}
		checkViewport(t, m)
	})
}

func TestSessionSoak(t *testing.T) {
	if os.Getenv("MR_DEEP") == "" {
		t.Skip("make deep")
	}
	duration := time.Duration(0)
	if raw := os.Getenv("MR_SOAK"); raw != "" {
		var err error
		duration, err = time.ParseDuration(raw)
		if err != nil || duration <= 0 {
			t.Fatalf("invalid MR_SOAK %q", raw)
		}
	}
	const sessions = 32
	// Warm shared assets before measuring the incremental cost of a model.
	warm := goldenModel(t, "game", 104, 40, nil)
	_ = warm.View()
	runtime.GC()
	var initial runtime.MemStats
	runtime.ReadMemStats(&initial)
	models := make([]*Model, sessions)
	for i := range models {
		models[i] = goldenModel(t, "game", 104, 40, nil)
	}
	runtime.GC()
	var ready runtime.MemStats
	runtime.ReadMemStats(&ready)
	runtime.KeepAlive(warm)
	t.Logf("approximate idle heap per model: %d bytes", (int64(ready.HeapAlloc)-int64(initial.HeapAlloc))/sessions)
	var base uint64
	started := time.Now()
	for round := 0; round < 6 || time.Since(started) < duration; round++ {
		var wg sync.WaitGroup
		for _, m := range models {
			wg.Go(func() {
				for i := range 250 {
					m.Scroll = i % 36
					_ = m.View()
				}
			})
		}
		wg.Wait()
		runtime.GC()
		var mem runtime.MemStats
		runtime.ReadMemStats(&mem)
		if round == 0 {
			base = mem.HeapAlloc
		}
		t.Logf("%d frames, %d live bytes, %d goroutines", (round+1)*250*sessions, mem.HeapAlloc, runtime.NumGoroutine())
		if mem.HeapAlloc > base+8<<20 {
			t.Fatal("retained heap grew by more than 8 MiB")
		}
	}
	runtime.KeepAlive(models)
}
