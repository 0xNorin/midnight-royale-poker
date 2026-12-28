package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/art"
)

func highScoresModel(fetcher HighScoresFetcher, offline bool) *Model {
	a := fixture().Assets
	a.Collections = map[string]*art.Art{}
	for _, key := range []string{
		"grand-riviera-hotel-collection",
		"azure-palms-resort-collection-available",
		"starlight-lodge-collection-available",
	} {
		a.Collections[key] = testArt(collectionColumns-2, collectionRows-2, "▀")
	}
	m := New(Config{
		Screen:               "collection",
		DisableSave:          true,
		AdultContentAccepted: true,
		HighScores:           fetcher,
		HighScoresOffline:    offline,
	}, a)
	m.resize(104, 40)
	return m
}

func runPendingCmd(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			if sub != nil {
				runPendingCmd(m, sub)
			}
		}
		return
	}
	if msg != nil {
		m.Update(msg)
	}
}

func TestHighScoresHTTPFetcherTopTenAndSanitization(t *testing.T) {
	type entry struct {
		Rank     int    `json:"rank"`
		Nickname string `json:"nickname"`
		Total    int    `json:"total"`
	}
	entries := make([]entry, 0, 12)
	for i := 1; i <= 12; i++ {
		nick := fmt.Sprintf("PLR%02d", i)
		if i == 1 {
			nick = "ACE\x1b[31m"
		}
		entries = append(entries, entry{Rank: i, Nickname: nick, Total: 120000 - (i-1)*500})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/highscores" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"generated_at_unix": 1700000000,
			"score_version":     1,
			"collections": []map[string]any{
				{
					"id":          string(CollectionGrandRivieraHotel),
					"name":        "Grand Riviera Hotel Collection",
					"roster_size": 12,
					"max_score":   120000,
					"entries":     entries,
				},
				{
					"id":          string(CollectionAzurePalmsResort),
					"name":        "The Azure Palms Resort Collection",
					"roster_size": 12,
					"max_score":   120000,
					"entries": []entry{
						{Rank: 1, Nickname: "CYAN1", Total: 115000},
					},
				},
				{
					"id":          string(CollectionStarlightLodge),
					"name":        "The Starlight Lodge Collection",
					"roster_size": 12,
					"max_score":   120000,
					"entries":     []entry{},
				},
			},
		})
	}))
	defer srv.Close()

	fetcher := NewHTTPHighScoresFetcher(srv.URL, srv.Client())
	res, err := fetcher.FetchHighScores(context.Background())
	if err != nil {
		t.Fatalf("FetchHighScores: %v", err)
	}
	gr := res.Collections[CollectionGrandRivieraHotel]
	if len(gr.Entries) != 10 {
		t.Fatalf("Grand Riviera entries = %d, want 10 (Top 10 cap)", len(gr.Entries))
	}
	if strings.Contains(gr.Entries[0].Nickname, "\x1b") {
		t.Fatalf("escape sequence leaked into nickname: %q", gr.Entries[0].Nickname)
	}
	if gr.Entries[0].Total != 120000 || gr.Entries[9].Nickname != "PLR10" {
		t.Fatalf("unexpected top/10th entries: first=%+v tenth=%+v", gr.Entries[0], gr.Entries[9])
	}

	// Render inside the UI model and verify Top 10, OSC 8 web link, and collection switching.
	m := highScoresModel(fetcher, false)
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'h', Text: "h"}))
	if m.Modal != "highscores" {
		t.Fatalf("pressing H: modal=%q want highscores", m.Modal)
	}
	runPendingCmd(m, cmd)

	raw := m.View().Content
	plain := ansi.Strip(raw)
	if !strings.Contains(plain, "HIGH SCORES") && !strings.Contains(plain, "H I G H   S C O R E S") {
		t.Fatalf("missing high scores title:\n%s", plain)
	}
	if !strings.Contains(plain, "SSH Verified only") {
		t.Fatalf("missing SSH Verified only notice in high scores modal:\n%s", plain)
	}
	if !strings.Contains(plain, "PLR10") || strings.Contains(plain, "PLR11") {
		t.Fatalf("modal should display #10 and cap before #11")
	}
	if !strings.Contains(plain, HighScoresWebURL) {
		t.Fatalf("missing visible web URL %q", HighScoresWebURL)
	}
	wantLink := ansi.SetHyperlink(HighScoresWebURL) + HighScoresWebURL + ansi.ResetHyperlink()
	if !strings.Contains(raw, wantLink) {
		t.Fatalf("missing OSC 8 hyperlink for %q", HighScoresWebURL)
	}
	if got := m.highScoresTheme(m.theme()).Accent; got != collectionAccent(CollectionGrandRivieraHotel) {
		t.Fatalf("Grand Riviera modal accent = %q, want %q", got, collectionAccent(CollectionGrandRivieraHotel))
	}

	// Switch to Azure Palms inside modal: modal accent turns cyan, real entry ranks #1 ahead of arcade seeds.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if got := m.highScoresTheme(m.theme()).Accent; got != collectionAccent(CollectionAzurePalmsResort) {
		t.Fatalf("Azure modal accent = %q, want %q", got, collectionAccent(CollectionAzurePalmsResort))
	}
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "CYAN1") || !strings.Contains(plain, "115,000") || !strings.Contains(plain, "VIC") || strings.Contains(plain, "JAX") {
		t.Fatalf("Azure leaderboard should show CYAN1 #1 followed by arcade seeds through BOB (pushing JAX off):\n%s", plain)
	}

	// Switch to Starlight Lodge: modal accent turns green and displays classic arcade Hall of Fame seeds.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	if got := m.highScoresTheme(m.theme()).Accent; got != collectionAccent(CollectionStarlightLodge) {
		t.Fatalf("Starlight modal accent = %q, want %q", got, collectionAccent(CollectionStarlightLodge))
	}
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "C64") || !strings.Contains(plain, "10,000") || !strings.Contains(plain, "AMY") || !strings.Contains(plain, "500") {
		t.Fatalf("Starlight arcade seeds missing:\n%s", plain)
	}

	// Closing with Esc preserves the underlying selected collection.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if m.Modal != "" {
		t.Fatalf("Esc did not close modal: %q", m.Modal)
	}
	if m.SelectedCollection != CollectionGrandRivieraHotel {
		t.Fatalf("closing modal altered SelectedCollection to %q", m.SelectedCollection)
	}
}

func TestHighScoresOpenByClickTabAndOfflineErrorRetry(t *testing.T) {
	// Offline mode: never fails or hangs, shows clear message.
	off := highScoresModel(nil, true)
	h := findCollectionHit(off, "collection-highscores")
	if h == nil {
		t.Fatal("missing collection-highscores hit button")
	}
	click(off, *h)
	if off.Modal != "highscores" {
		t.Fatalf("clicking High Scores button: modal=%q want highscores", off.Modal)
	}
	if plain := ansi.Strip(off.View().Content); !strings.Contains(plain, "Offline mode") || !strings.Contains(plain, HighScoresWebURL) {
		t.Fatalf("offline modal missing expected text:\n%s", plain)
	}

	// Error then retry via R key.
	var calls atomic.Int32
	flaky := HighScoresFetcherFunc(func(context.Context) (HighScoresResponse, error) {
		if calls.Add(1) == 1 {
			return HighScoresResponse{}, errors.New("network down")
		}
		return HighScoresResponse{
			Collections: map[CollectionID]CollectionHighScores{
				CollectionGrandRivieraHotel: {
					ID:         CollectionGrandRivieraHotel,
					Name:       "Grand Riviera Hotel Collection",
					RosterSize: 12,
					MaxScore:   120000,
					Entries:    []HighScoreEntry{{Rank: 1, Nickname: "NORIN", Total: 119500}},
				},
			},
		}, nil
	})
	m := highScoresModel(flaky, false)
	// Open via Tab + Enter.
	m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	if !m.CollectionHighScoresFocus {
		t.Fatal("Tab did not focus High Scores button")
	}
	_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if m.Modal != "highscores" {
		t.Fatalf("Enter on focused High Scores: modal=%q", m.Modal)
	}
	runPendingCmd(m, cmd)
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "Could not load high scores") {
		t.Fatalf("expected error message after failed fetch:\n%s", plain)
	}

	// Retry with R.
	_, retryCmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	runPendingCmd(m, retryCmd)
	if plain := ansi.Strip(m.View().Content); !strings.Contains(plain, "NORIN") || !strings.Contains(plain, "119,500") {
		t.Fatalf("retry did not populate scores:\n%s", plain)
	}
}

func TestHighScoresFitsAllSizesAndASCII(t *testing.T) {
	fetcher := HighScoresFetcherFunc(func(context.Context) (HighScoresResponse, error) {
		return HighScoresResponse{
			Collections: map[CollectionID]CollectionHighScores{
				CollectionGrandRivieraHotel: {
					ID:         CollectionGrandRivieraHotel,
					Name:       "Grand Riviera Hotel Collection",
					RosterSize: 12,
					MaxScore:   120000,
					Entries: []HighScoreEntry{
						{Rank: 1, Nickname: "GOLD", Total: 120000},
						{Rank: 2, Nickname: "SILVER", Total: 110000},
						{Rank: 3, Nickname: "BRONZE", Total: 100000},
					},
				},
			},
		}, nil
	})
	for _, ascii := range []bool{false, true} {
		for _, sz := range [][2]int{{100, 35}, {104, 40}, {140, 50}} {
			m := highScoresModel(fetcher, false)
			m.Config.ASCII = ascii
			m.resize(sz[0], sz[1])
			_, cmd := m.Update(tea.KeyPressMsg(tea.Key{Code: 'h', Text: "h"}))
			runPendingCmd(m, cmd)
			raw := m.View().Content
			lines := strings.Split(ansi.Strip(raw), "\n")
			if len(lines) != sz[1] {
				t.Fatalf("ascii=%v %dx%d: rows=%d want %d", ascii, sz[0], sz[1], len(lines), sz[1])
			}
			for r, line := range lines {
				if w := ansi.StringWidth(line); w != sz[0] {
					t.Fatalf("ascii=%v %dx%d row %d: width=%d want %d", ascii, sz[0], sz[1], r, w, sz[0])
				}
			}
			if ascii {
				// Inspect the modal's own interior/border rectangle (excluding the
				// underlying collection artwork frame behind the modal).
				mw := min(76, sz[0]-6)
				const mh = 22
				mx, my := (sz[0]-mw)/2, (sz[1]-mh)/2
				for row := my; row < my+mh; row++ {
					runes := []rune(lines[row])
					seg := string(runes[mx : mx+mw])
					for _, bad := range []string{"╭", "─", "│", "█", "░", "✦", "›", "←", "→"} {
						if strings.Contains(seg, bad) {
							t.Fatalf("ascii=true %dx%d modal row %d emitted non-ASCII glyph %q: %q", sz[0], sz[1], row, bad, seg)
						}
					}
				}
			}
		}
	}
}

func TestHighScoresArcadeSeedsTieBreakAndFalloff(t *testing.T) {
	// Equal score: real player ranks #1 ahead of seed ACE (#2), and two tied real players share #1.
	board := CollectionHighScores{
		ID:         CollectionGrandRivieraHotel,
		Name:       "Grand Riviera Hotel Collection",
		RosterSize: 12,
		MaxScore:   120000,
		Entries: []HighScoreEntry{
			{Rank: 1, Nickname: "REAL1", Total: 10000},
			{Rank: 1, Nickname: "REAL2", Total: 10000},
		},
	}
	got := HighScoresDisplayEntries(board, 1)
	if len(got) != 10 {
		t.Fatalf("len = %d, want 10", len(got))
	}
	if got[0].Nickname != "REAL1" || got[0].Rank != 1 || got[1].Nickname != "REAL2" || got[1].Rank != 1 {
		t.Fatalf("tied real players must both be #1 ahead of seed: %+v", got[:3])
	}
	if got[2].Nickname != "ACE" || got[2].Rank != 3 || got[9].Nickname != "ZAP" {
		t.Fatalf("seeds should follow real entries and drop bottom two seeds (C64, AAA): %+v", got)
	}

	// 10 real players >= 500 push every arcade seed off the Top 10.
	full := CollectionHighScores{
		ID:         CollectionGrandRivieraHotel,
		RosterSize: 12,
		MaxScore:   120000,
	}
	for i := range 10 {
		full.Entries = append(full.Entries, HighScoreEntry{Rank: i + 1, Nickname: fmt.Sprintf("P%02d", i+1), Total: 50000 - i*500})
	}
	gotFull := HighScoresDisplayEntries(full, 1)
	for _, e := range gotFull {
		if !strings.HasPrefix(e.Nickname, "P") {
			t.Fatalf("seed %q remained after 10 higher real entries: %+v", e.Nickname, gotFull)
		}
	}

	// Non-matching score_version falls back cleanly to empty state without seeding.
	empty := CollectionHighScores{ID: CollectionGrandRivieraHotel, RosterSize: 12, MaxScore: 120000}
	if gotV2 := HighScoresDisplayEntries(empty, 2); len(gotV2) != 0 {
		t.Fatalf("unexpected seeds for score_version=2: %+v", gotV2)
	}
}
