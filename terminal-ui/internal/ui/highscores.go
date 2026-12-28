package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

const (
	// HighScoresWebURL is the fixed public Hall of Fame web address displayed in
	// the Collection High Scores modal and on the exit screen.
	HighScoresWebURL = "https://play.0xnorin.app/highscores"

	highScoresTopN         = 10
	highScoresFetchTimeout = 4 * time.Second
	highScoresClientTTL    = 30 * time.Second
	highScoresMaxBodyBytes = 256 << 10
)

// HighScoreEntry is one ranked player row on a collection's Top 10 board.
type HighScoreEntry struct {
	Rank     int
	Nickname string
	Total    int
}

// CollectionHighScores holds the public Top 10 ranking for one collection.
type CollectionHighScores struct {
	ID         CollectionID
	Name       string
	RosterSize int
	MaxScore   int
	Entries    []HighScoreEntry
}

// HighScoresResponse holds the public Top 10 leaderboards keyed by collection ID.
type HighScoresResponse struct {
	GeneratedAtUnix int64
	ScoreVersion    int
	Collections     map[CollectionID]CollectionHighScores
}

type arcadeSeed struct {
	nickname string
	total    int
}

const (
	arcadeSeedRosterSize = 12
	arcadeSeedMaxScore   = 120000
)

// arcadeSeeds mirrors ARCADE_SEEDS in internal/profileapi/highscores.html so
// the in-game High Scores modal and https://play.0xnorin.app/highscores always
// display the exact same classic arcade Top 10 while keeping SQLite and
// /api/highscores strictly limited to real players.
var arcadeSeeds = map[CollectionID][]arcadeSeed{
	CollectionGrandRivieraHotel: {
		{"ACE", 10000}, {"SID", 8000}, {"MAX", 6500}, {"VIC", 5000}, {"JAX", 4000},
		{"AMY", 3000}, {"BOB", 2000}, {"ZAP", 1500}, {"C64", 1000}, {"AAA", 500},
	},
	CollectionAzurePalmsResort: {
		{"VIC", 10000}, {"AMY", 8000}, {"C64", 6500}, {"ZAP", 5000}, {"AAA", 4000},
		{"MAX", 3000}, {"SID", 2000}, {"ACE", 1500}, {"BOB", 1000}, {"JAX", 500},
	},
	CollectionStarlightLodge: {
		{"C64", 10000}, {"ZAP", 8000}, {"JAX", 6500}, {"BOB", 5000}, {"SID", 4000},
		{"ACE", 3000}, {"AAA", 2000}, {"MAX", 1500}, {"VIC", 1000}, {"AMY", 500},
	},
}

// HighScoresDisplayEntries merges real public entries with classic arcade seed
// entries using the exact same sorting, real-over-seed tie-breaking, and
// 10-slot falloff rules as https://play.0xnorin.app/highscores.
func HighScoresDisplayEntries(board CollectionHighScores, scoreVersion int) []HighScoreEntry {
	seeds, hasSeeds := arcadeSeeds[board.ID]
	canSeed := scoreVersion == progress.RoyalScoreVersion &&
		board.RosterSize == arcadeSeedRosterSize &&
		board.MaxScore == arcadeSeedMaxScore &&
		hasSeeds

	if !canSeed {
		limit := min(len(board.Entries), highScoresTopN)
		out := make([]HighScoreEntry, 0, limit)
		for i := range limit {
			e := board.Entries[i]
			rank := e.Rank
			if rank <= 0 {
				rank = i + 1
			}
			nick := e.Nickname
			if nick == "" {
				nick = "PLAYER"
			}
			out = append(out, HighScoreEntry{Rank: rank, Nickname: nick, Total: max(0, e.Total)})
		}
		return out
	}

	type mergedItem struct {
		real     bool
		apiIndex int
		nickname string
		total    int
	}
	merged := make([]mergedItem, 0, len(board.Entries)+len(seeds))
	for i, e := range board.Entries {
		nick := e.Nickname
		if nick == "" {
			nick = "PLAYER"
		}
		merged = append(merged, mergedItem{
			real:     true,
			apiIndex: i,
			nickname: nick,
			total:    max(0, e.Total),
		})
	}
	for i, s := range seeds {
		merged = append(merged, mergedItem{
			real:     false,
			apiIndex: i,
			nickname: s.nickname,
			total:    s.total,
		})
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].total != merged[j].total {
			return merged[i].total > merged[j].total
		}
		if merged[i].real != merged[j].real {
			return merged[i].real
		}
		return merged[i].apiIndex < merged[j].apiIndex
	})

	limit := min(len(merged), highScoresTopN)
	out := make([]HighScoreEntry, 0, limit)
	lastRealRank := 0
	hasLastReal := false
	lastRealTotal := 0
	for i := range limit {
		item := merged[i]
		pos := i + 1
		rank := pos
		if item.real {
			if hasLastReal && item.total == lastRealTotal {
				rank = lastRealRank
			} else {
				lastRealRank = rank
				lastRealTotal = item.total
				hasLastReal = true
			}
		}
		out = append(out, HighScoreEntry{
			Rank:     rank,
			Nickname: item.nickname,
			Total:    item.total,
		})
	}
	return out
}

// HighScoresFetcher loads public collection high scores without blocking UI rendering.
type HighScoresFetcher interface {
	FetchHighScores(ctx context.Context) (HighScoresResponse, error)
}

// HighScoresFetcherFunc adapts a plain function to HighScoresFetcher.
type HighScoresFetcherFunc func(ctx context.Context) (HighScoresResponse, error)

func (f HighScoresFetcherFunc) FetchHighScores(ctx context.Context) (HighScoresResponse, error) {
	return f(ctx)
}

type httpHighScoresFetcher struct {
	endpoint string
	client   *http.Client
}

// NewHTTPHighScoresFetcher returns a read-only HTTPS fetcher for the desktop
// client targeting <serverURL>/api/highscores.
func NewHTTPHighScoresFetcher(serverURL string, client *http.Client) HighScoresFetcher {
	base := strings.TrimRight(strings.TrimSpace(serverURL), "/")
	if base == "" {
		base = "https://play.0xnorin.app"
	}
	if client == nil {
		client = &http.Client{Timeout: highScoresFetchTimeout}
	}
	return &httpHighScoresFetcher{
		endpoint: base + "/api/highscores",
		client:   client,
	}
}

type apiHighScoresPayload struct {
	GeneratedAtUnix int64 `json:"generated_at_unix"`
	ScoreVersion    int   `json:"score_version"`
	Collections     []struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		RosterSize int    `json:"roster_size"`
		MaxScore   int    `json:"max_score"`
		Entries    []struct {
			Rank     int    `json:"rank"`
			Nickname string `json:"nickname"`
			Total    int    `json:"total"`
		} `json:"entries"`
	} `json:"collections"`
}

func (f *httpHighScoresFetcher) FetchHighScores(ctx context.Context) (HighScoresResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.endpoint, nil)
	if err != nil {
		return HighScoresResponse{}, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := f.client.Do(req)
	if err != nil {
		return HighScoresResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return HighScoresResponse{}, fmt.Errorf("highscores api status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, highScoresMaxBodyBytes))
	if err != nil {
		return HighScoresResponse{}, err
	}
	var raw apiHighScoresPayload
	if err := json.Unmarshal(body, &raw); err != nil {
		return HighScoresResponse{}, err
	}
	out := HighScoresResponse{
		GeneratedAtUnix: raw.GeneratedAtUnix,
		ScoreVersion:    raw.ScoreVersion,
		Collections:     make(map[CollectionID]CollectionHighScores, len(raw.Collections)),
	}
	for _, col := range raw.Collections {
		id := CollectionID(col.ID)
		entries := make([]HighScoreEntry, 0, min(len(col.Entries), highScoresTopN))
		for i, e := range col.Entries {
			if i >= highScoresTopN {
				break
			}
			nick := profile.SanitizeNicknameForRender(e.Nickname)
			if nick == "" {
				nick = "PLAYER"
			}
			rank := e.Rank
			if rank <= 0 {
				rank = i + 1
			}
			entries = append(entries, HighScoreEntry{
				Rank:     rank,
				Nickname: nick,
				Total:    max(0, e.Total),
			})
		}
		out.Collections[id] = CollectionHighScores{
			ID:         id,
			Name:       col.Name,
			RosterSize: col.RosterSize,
			MaxScore:   col.MaxScore,
			Entries:    entries,
		}
	}
	return out, nil
}

type highScoresState struct {
	collection CollectionID
	focus      int // index into highScoresButtons()
	loading    bool
	loaded     bool
	errMsg     string
	data       HighScoresResponse
	fetchedAt  time.Time
	gen        uint64
	pendingCmd tea.Cmd
}

type highScoresResultMsg struct {
	Gen  uint64
	Data HighScoresResponse
	Err  error
}

var highScoresWebLinkReplacer = strings.NewReplacer(
	HighScoresWebURL, ansi.SetHyperlink(HighScoresWebURL)+HighScoresWebURL+ansi.ResetHyperlink(),
)

func (m *Model) openHighScores() {
	if m.Screen != "collection" || m.adultContentPending {
		return
	}
	m.hs.collection = m.SelectedCollection
	m.hs.errMsg = ""
	m.openModal("highscores")
	btns := m.highScoresButtons()
	m.hs.focus = len(btns) - 1 // Close focused by default

	if m.Config.HighScores == nil {
		m.hs.loading = false
		if m.Config.HighScoresOffline {
			m.hs.errMsg = "Offline mode — high scores unavailable."
		} else {
			m.hs.errMsg = "High scores unavailable."
		}
		return
	}
	if !m.hs.loaded || m.hs.fetchedAt.IsZero() || m.now().Sub(m.hs.fetchedAt) >= highScoresClientTTL {
		m.startHighScoresFetch()
	}
}

func (m *Model) closeHighScores() {
	m.hs.gen++
	m.hs.loading = false
	m.hs.pendingCmd = nil
	if m.Modal == "highscores" {
		m.Modal = ""
		m.ModalFocus = 0
	}
	m.clearPointer()
}

func (m *Model) startHighScoresFetch() {
	if m.Config.HighScores == nil {
		return
	}
	m.hs.gen++
	gen := m.hs.gen
	fetcher := m.Config.HighScores
	m.hs.loading = true
	m.hs.errMsg = ""
	m.hs.pendingCmd = func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), highScoresFetchTimeout)
		defer cancel()
		data, err := fetcher.FetchHighScores(ctx)
		return highScoresResultMsg{Gen: gen, Data: data, Err: err}
	}
}

func (m *Model) applyHighScoresResult(msg highScoresResultMsg) {
	if msg.Gen != m.hs.gen {
		return
	}
	m.hs.loading = false
	if msg.Err != nil {
		if errors.Is(msg.Err, context.DeadlineExceeded) {
			m.hs.errMsg = "High scores server timed out."
		} else {
			m.hs.errMsg = "Could not load high scores."
		}
		return
	}
	m.hs.data = msg.Data
	m.hs.loaded = true
	m.hs.fetchedAt = m.now()
	m.hs.errMsg = ""
}

func (m *Model) highScoresCollectionIndex() int {
	cols := Collections()
	for i, c := range cols {
		if c.ID == m.hs.collection {
			return i
		}
	}
	return 0
}

func (m *Model) highScoresCollectionEntry() Collection {
	return Collections()[m.highScoresCollectionIndex()]
}

func (m *Model) selectHighScoresCollection(delta int) {
	cols := Collections()
	if len(cols) == 0 {
		return
	}
	i := (m.highScoresCollectionIndex() + delta + len(cols)) % len(cols)
	m.hs.collection = cols[i].ID
}

func (m *Model) highScoresButtons() []pauseItem {
	var btns []pauseItem
	if m.Config.HighScores != nil {
		btns = append(btns, pauseItem{"hs:refresh", "Refresh"})
	}
	btns = append(btns, pauseItem{"hs:close", "Close"})
	return btns
}

func (m *Model) highScoresKey(k string) {
	btns := m.highScoresButtons()
	if m.hs.focus < 0 || m.hs.focus >= len(btns) {
		m.hs.focus = len(btns) - 1
	}
	switch k {
	case "esc", "h", "H":
		m.closeHighScores()
	case "left":
		m.selectHighScoresCollection(-1)
	case "right":
		m.selectHighScoresCollection(+1)
	case "1", "2", "3":
		idx := int(k[0] - '1')
		cols := Collections()
		if idx >= 0 && idx < len(cols) {
			m.hs.collection = cols[idx].ID
		}
	case "r", "R":
		if m.Config.HighScores != nil && !m.hs.loading {
			m.startHighScoresFetch()
		}
	case "tab", "down":
		if len(btns) > 0 {
			m.hs.focus = (m.hs.focus + 1) % len(btns)
		}
	case "shift+tab", "up":
		if len(btns) > 0 {
			m.hs.focus = (m.hs.focus + len(btns) - 1) % len(btns)
		}
	case "enter", "space":
		if m.hs.focus >= 0 && m.hs.focus < len(btns) {
			m.highScoresHit(btns[m.hs.focus].id)
		}
	}
}

func (m *Model) highScoresHit(id string) bool {
	if !strings.HasPrefix(id, "hs:") {
		return false
	}
	switch id {
	case "hs:prev":
		m.selectHighScoresCollection(-1)
	case "hs:next":
		m.selectHighScoresCollection(+1)
	case "hs:refresh":
		if m.Config.HighScores != nil && !m.hs.loading {
			m.startHighScoresFetch()
		}
	case "hs:close":
		m.closeHighScores()
	}
	return true
}

func highScoreBar(total, maxScore, width int, ascii bool) (filled, empty string) {
	if width <= 0 {
		return "", ""
	}
	n := 0
	if maxScore > 0 && total > 0 {
		n = (total*width + maxScore/2) / maxScore
		if n > width {
			n = width
		}
		if n < 1 {
			n = 1
		}
	}
	fGlyph, eGlyph := "█", "░"
	if ascii {
		fGlyph, eGlyph = "#", "-"
	}
	return strings.Repeat(fGlyph, n), strings.Repeat(eGlyph, width-n)
}

func (m *Model) highScoresTheme(base Theme) Theme {
	mt := base
	mt.Accent = collectionAccent(m.hs.collection)
	return mt
}

func (m *Model) highScoresModal(c *Canvas, t Theme) {
	c.Hits = nil
	t = m.highScoresTheme(t)
	pt := t
	pt.BG = t.Panel

	w := min(76, m.W-6)
	const h = 22
	x := (m.W - w) / 2
	y := (m.H - h) / 2
	inner := w - 6

	if !m.Config.ASCII {
		c.darkenRect(x+1, y+1, w, h, 42, 100)
	}
	c.fill(x, y, w, h, t.Panel)
	tl, tr, bl, br := m.sym("╭", "+"), m.sym("╮", "+"), m.sym("╰", "+"), m.sym("╯", "+")
	hz := '─'
	vt := "│"
	if m.Config.ASCII {
		hz = '-'
		vt = "|"
	}
	c.putStyled(x, y, tl, t.Accent, t.Panel, false)
	c.putRepeat(x+1, y, hz, max(0, w-2), t.Accent, t.Panel, false)
	c.putStyled(x+w-1, y, tr, t.Accent, t.Panel, false)
	c.putStyled(x, y+h-1, bl, t.Accent, t.Panel, false)
	c.putRepeat(x+1, y+h-1, hz, max(0, w-2), t.Accent, t.Panel, false)
	c.putStyled(x+w-1, y+h-1, br, t.Accent, t.Panel, false)
	for i := 1; i < h-1; i++ {
		c.putStyled(x, y+i, vt, t.Accent, t.Panel, false)
		c.putStyled(x+w-1, y+i, vt, t.Accent, t.Panel, false)
	}

	star := m.sym("✦", "*")
	sep := m.sym("·", "-")
	arrow := m.sym("›", ">")

	// Row y+2: Title in collection accent.
	title := star + "  H I G H   S C O R E S  " + sep + "  T O P   1 0  " + star
	if cell.PlainWidth(title) > inner {
		title = "HIGH SCORES " + sep + " TOP 10"
	}
	c.putStyled(x+(w-cell.PlainWidth(title))/2, y+2, title, t.Accent, t.Panel, true)

	// Row y+3: Collection selector (<  Collection Name  >  (1/3)).
	col := m.highScoresCollectionEntry()
	colIdx := m.highScoresCollectionIndex()
	cols := Collections()
	colLabel := col.Name
	counter := fmt.Sprintf("(%d/%d)", colIdx+1, len(cols))
	// Fixed pill width based on longest collection name so arrows never jump.
	maxColW := 0
	for _, cc := range cols {
		maxColW = max(maxColW, cell.PlainWidth(cc.Name))
	}
	// Layout: [<] + 2 + centered(colLabel, maxColW) + 2 + [>] + 2 + counter
	rowW := 3 + 2 + maxColW + 2 + 3 + 2 + len(counter)
	if rowW > inner {
		maxColW = max(12, inner-12-len(counter))
		if cell.PlainWidth(colLabel) > maxColW {
			colLabel = ansi.Truncate(colLabel, maxColW, "")
		}
		rowW = 3 + 2 + maxColW + 2 + 3 + 2 + len(counter)
	}
	sx := x + (w-rowW)/2
	c.button(sx, y+3, "<", "hs:prev", false, pt)
	namePad := (maxColW - cell.PlainWidth(colLabel)) / 2
	c.putStyled(sx+5+namePad, y+3, colLabel, t.Text, t.Panel, true)
	c.button(sx+5+maxColW+2, y+3, ">", "hs:next", false, pt)
	c.putStyled(sx+5+maxColW+7, y+3, counter, t.Muted, t.Panel, false)

	board, hasBoard := m.hs.data.Collections[col.ID]
	maxScore := board.MaxScore
	rosterSize := board.RosterSize
	if maxScore <= 0 {
		maxScore = 120000
	}
	if rosterSize <= 0 {
		rosterSize = 12
	}
	var displayEntries []HighScoreEntry
	if hasBoard {
		displayEntries = HighScoresDisplayEntries(board, m.hs.data.ScoreVersion)
	}

	// Row y+4: Top divider with SSH Verified only badge.
	c.putRepeat(x+3, y+4, hz, inner, t.Muted, t.Panel, false)
	verifiedTag := " SSH Verified only "
	if cell.PlainWidth(verifiedTag) <= inner-4 {
		c.putStyled(x+(w-cell.PlainWidth(verifiedTag))/2, y+4, verifiedTag, t.Good, t.Panel, true)
	}

	// Rows y+5 .. y+15: Header + 10 leaderboard rows (or compact status).
	tableW := min(58, inner)
	tx := x + (w-tableW)/2

	switch {
	case m.hs.loading && !m.hs.loaded:
		msg := "Loading..."
		c.putStyled(x+(w-cell.PlainWidth(msg))/2, y+10, msg, t.Accent, t.Panel, true)

	case m.hs.errMsg != "" && !m.hs.loaded:
		errText := m.hs.errMsg
		if cell.PlainWidth(errText) > inner {
			errText = ansi.Truncate(errText, inner, "")
		}
		c.putStyled(x+(w-cell.PlainWidth(errText))/2, y+9, errText, t.Bad, t.Panel, true)
		if m.Config.HighScores != nil {
			hint := "Press R to retry."
			c.putStyled(x+max(3, (w-cell.PlainWidth(hint))/2), y+11, hint, t.Muted, t.Panel, false)
		}

	case !hasBoard || len(displayEntries) == 0:
		emptyTitle := "No public high scores yet."
		emptySub := fmt.Sprintf("Complete all %d opponents to qualify.", rosterSize)
		c.putStyled(x+max(3, (w-cell.PlainWidth(emptyTitle))/2), y+9, emptyTitle, t.Text, t.Panel, true)
		c.putStyled(x+max(3, (w-cell.PlainWidth(emptySub))/2), y+11, emptySub, t.Muted, t.Panel, false)

	default:
		// Table header on y+5.
		// Columns within tableW=58:
		// rank(4) + 3 + player(12) + 4 + score(10) + 4 + bar(12) + 2 + pct(4) = 55
		const (
			colRank   = 0
			colPlayer = 7
			colScore  = 23
			colBar    = 37
			colPct    = 51
		)
		c.putStyled(tx+colRank, y+5, "RANK", t.Muted, t.Panel, true)
		c.putStyled(tx+colPlayer, y+5, "PLAYER", t.Muted, t.Panel, true)
		c.putStyled(tx+colScore, y+5, fmt.Sprintf("%10s", "SCORE"), t.Muted, t.Panel, true)
		c.putStyled(tx+colBar, y+5, "COMPLETION", t.Muted, t.Panel, true)

		limit := min(len(displayEntries), highScoresTopN)
		for i := range limit {
			e := displayEntries[i]
			ry := y + 6 + i

			rankColor := t.Muted
			nameColor := t.Text
			scoreColor := t.Accent
			bold := false
			switch e.Rank {
			case 1:
				rankColor = "#FFE0A0"
				nameColor = "#FFE0A0"
				scoreColor = "#FFE0A0"
				bold = true
			case 2:
				rankColor = "#E2E6F3"
				bold = true
			case 3:
				rankColor = "#E5A978"
				bold = true
			}

			rankStr := fmt.Sprintf("#%-3d", e.Rank)
			scoreStr := fmt.Sprintf("%10s", num(e.Total))
			pct := 0
			if maxScore > 0 {
				if e.Total >= maxScore {
					pct = 100
				} else {
					pct = min(99, (e.Total*100+maxScore/2)/maxScore)
				}
			}
			pctStr := fmt.Sprintf("%3d%%", pct)
			filled, empty := highScoreBar(e.Total, maxScore, 12, m.Config.ASCII)

			c.putStyled(tx+colRank, ry, rankStr, rankColor, t.Panel, bold)
			c.putStyled(tx+colPlayer, ry, e.Nickname, nameColor, t.Panel, bold)
			c.putStyled(tx+colScore, ry, scoreStr, scoreColor, t.Panel, true)
			barColor := t.Accent
			if e.Rank == 1 {
				barColor = "#FFE0A0"
			}
			c.putStyled(tx+colBar, ry, filled, barColor, t.Panel, false)
			c.putStyled(tx+colBar+cell.PlainWidth(filled), ry, empty, t.Muted, t.Panel, false)
			c.putStyled(tx+colPct, ry, pctStr, t.Muted, t.Panel, false)
		}
	}

	// Row y+16: Bottom divider (with subtle refresh status if re-fetching).
	c.putRepeat(x+3, y+16, hz, inner, t.Muted, t.Panel, false)
	if m.hs.loading && m.hs.loaded {
		badge := " Refreshing... "
		c.putStyled(x+(w-len(badge))/2, y+16, badge, t.Accent, t.Panel, true)
	} else if m.hs.errMsg != "" && m.hs.loaded {
		badge := " Refresh failed "
		c.putStyled(x+(w-len(badge))/2, y+16, badge, t.Bad, t.Panel, true)
	}

	// Row y+17: Clickable OSC 8 web Hall of Fame link.
	linkPrefix := "Hall of Fame " + arrow + " "
	linkTotal := cell.PlainWidth(linkPrefix) + len(HighScoresWebURL)
	lx := x + max(3, (w-linkTotal)/2)
	c.putStyled(lx, y+17, linkPrefix, t.Muted, t.Panel, false)
	c.putStyled(lx+cell.PlainWidth(linkPrefix), y+17, HighScoresWebURL, t.Accent, t.Panel, true)

	// Row y+19: Action buttons.
	btns := m.highScoresButtons()
	if m.hs.focus < 0 || m.hs.focus >= len(btns) {
		m.hs.focus = len(btns) - 1
	}
	centeredButtonRow(c, y+19, btns, func(i int) bool { return i == m.hs.focus }, pt)

	// Row y+20: Compact keyboard hint.
	hint := m.sym("← →", "<- ->") + " switch " + sep + " Esc close"
	if m.Config.HighScores != nil {
		hint = m.sym("← →", "<- ->") + " switch " + sep + " R refresh " + sep + " Esc close"
	}
	c.putStyled(x+max(3, (w-cell.PlainWidth(hint))/2), y+20, hint, t.Muted, t.Panel, false)
}
