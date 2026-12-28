package sshserver

import (
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/directterm"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/sfx"
	"midnight-royale/internal/ui"
)

// AudioSession is the per-connection optional local-audio handle returned by
// AudioSessionProvider. Every method must be non-blocking and safe to call
// concurrently so a slow or absent audio client can never stall gameplay.
type AudioSession = sfx.AudioSession

// AudioPairInfo describes the optional sound pack and pairing details rendered
// in the SSH lobby menu.
type AudioPairInfo = sfx.AudioPairInfo

// AudioSessionProvider creates one isolated AudioSession per SSH connection.
type AudioSessionProvider = sfx.AudioSessionProvider

// memAdultContent is an in-memory 18+ acceptance record scoped strictly to one
// SSH connection. Every new SSH connection sees the standard 18+ gate, and
// nothing is ever written to the server host's filesystem.
type memAdultContent struct {
	mu       sync.Mutex
	accepted bool
}

func (a *memAdultContent) Status() (bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.accepted, nil
}

func (a *memAdultContent) Accept() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.accepted = true
	return nil
}

// SessionOptions configures one isolated SSH game session.
type SessionOptions struct {
	ASCII                     bool
	ReducedMotion             bool
	DeterministicSeed         int64
	AllowSeededProfileForTest bool
	Audio                     AudioSession
	Profile                   profile.Session
	ProfileNotice             string
	HighScores                ui.HighScoresFetcher
}

// NewGameModel constructs one fully isolated, ephemeral Midnight Royale model
// sharing only immutable artwork with other sessions. All 36 opponents and all
// 180 scenes are playable; audio starts muted unless explicitly enabled.
func NewGameModel(shared *ui.Assets, opts SessionOptions) *ui.Model {
	cfg := ui.Config{
		Screen:                    "opening",
		Character:                 "amy",
		DisableSave:               true, // ephemeral session: never touch host disk
		Hosted:                    true, // disable all developer/fixture shortcuts in hosted play
		ASCII:                     opts.ASCII,
		ReducedMotion:             opts.ReducedMotion,
		DeterministicSeed:         opts.DeterministicSeed,
		AllowSeededProfileForTest: opts.AllowSeededProfileForTest,
		AdultContent:              &memAdultContent{},
		Profile:                   opts.Profile,
		HighScores:                opts.HighScores,
	}
	m := ui.New(cfg, shared.Clone())
	m.SoundEffects = false
	if opts.Audio != nil {
		m.Audio = opts.Audio
		opts.Audio.SetEnabled(false)
	}
	if opts.Profile != nil && opts.Profile.Attached() {
		m.ApplyProfileSnapshot(opts.Profile.Snapshot())
	}
	return m
}

type menuView int

const (
	viewLobby menuView = iota
	viewAudio
	viewAbout
	viewGame
)

const (
	openBrowserButtonLabel = "Ctrl+Click Open Browser"
	copyLinkButtonLabel    = "L: Copy link"
	startAudioButtonLabel  = "Start Midnight Royale (with audio)"
	skipAudioButtonLabel   = "Skip audio — play muted"
	skipAudioASCIILabel    = "Skip audio - play muted"
	backToMenuButtonLabel  = "Back to menu"
)

type menuHit struct {
	id         string
	x, y, w, h int
}

// MenuModel wraps the shared *ui.Model behind a thin SSH game menu so players
// can jump straight into Midnight Royale (with sound off by default), opt into
// local audio pairing, view controls, or quit cleanly.
type MenuModel struct {
	game          *ui.Model
	audio         AudioSession
	profile       profile.Session
	profileNotice string
	view          menuView
	focus         int
	audioFocus    int
	hoverID       string
	copyNotice    string
	w, h          int
	maxW, maxH    int
	ascii         bool
	closeOnce     sync.Once
}

// NewMenuModel creates a new SSH session model. If direct is true, it skips the
// lobby menu and starts directly in Midnight Royale (with sound off).
func NewMenuModel(shared *ui.Assets, opts SessionOptions, direct bool, maxW, maxH int) *MenuModel {
	m := &MenuModel{
		game:          NewGameModel(shared, opts),
		audio:         opts.Audio,
		profile:       opts.Profile,
		profileNotice: opts.ProfileNotice,
		view:          viewLobby,
		w:             104,
		h:             40,
		maxW:          maxW,
		maxH:          maxH,
		ascii:         opts.ASCII,
	}
	if direct {
		m.view = viewGame
	}
	return m
}

// GameModel returns the underlying shared Midnight Royale model.
func (m *MenuModel) GameModel() *ui.Model { return m.game }

// Close releases per-session resources (bot goroutines, profile reservations,
// and optional audio pairing) on disconnect. Safe to call concurrently and
// multiple times without mutating Bubble Tea game model fields.
func (m *MenuModel) Close() {
	m.closeOnce.Do(func() {
		if m.game != nil {
			m.game.Close()
		}
		if m.profile != nil {
			_ = m.profile.Close()
		}
		if m.audio != nil {
			m.audio.Close()
		}
	})
}

func (m *MenuModel) clampSize(w, h int) (int, int) {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if m.maxW > 0 && w > m.maxW {
		w = m.maxW
	}
	if m.maxH > 0 && h > m.maxH {
		h = m.maxH
	}
	return w, h
}

func (m *MenuModel) Init() tea.Cmd {
	if m.view == viewGame {
		return m.game.Init()
	}
	return nil
}

type audioPairedMsg struct{}

func (m *MenuModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case audioPairedMsg:
		// User explicitly paired their browser with this SSH session: enable
		// audio automatically (even if they already entered the game before
		// finishing pairing), start any active scene ambience immediately, and
		// trigger an immediate redraw of the audio menu.
		if m.audio != nil && !m.game.SoundEffects {
			m.game.SoundEffects = true
			m.audio.SetEnabled(true)
			m.game.SyncSceneAmbience()
		}
		return m, nil
	case tea.WindowSizeMsg:
		w, h := m.clampSize(v.Width, v.Height)
		m.w, m.h = w, h
		if m.view == viewGame {
			_, cmd := m.game.Update(tea.WindowSizeMsg{Width: w, Height: h})
			return m, cmd
		}
		// Do not forward WindowSizeMsg to m.game while still in the SSH lobby:
		// forwarding and discarding its returned cmd would leave m.game's
		// opening animation pending=true with a dropped tick, freezing the
		// intro at t=0. startGame() delivers the exact dimensions and starts
		// the opening choreography freshly at t=0 when the player launches.
		return m, nil
	}

	if m.view == viewGame {
		_, cmd := m.game.Update(msg)
		return m, cmd
	}

	switch v := msg.(type) {
	case tea.KeyPressMsg:
		k := v.String()
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		switch m.view {
		case viewLobby:
			return m.updateLobbyKey(k)
		case viewAudio:
			return m.updateAudioKey(k)
		case viewAbout:
			if k == "esc" || k == "enter" || k == "space" || k == "b" || k == "q" {
				m.view = viewLobby
				m.hoverID = ""
			}
			return m, nil
		}
	case tea.MouseMotionMsg:
		m.hoverID = m.hitAt(v.Mouse().X, v.Mouse().Y)
		return m, nil
	case tea.MouseClickMsg:
		if v.Mouse().Button == tea.MouseLeft {
			return m.updateMenuClick(v.Mouse().X, v.Mouse().Y)
		}
	}
	return m, nil
}

func (m *MenuModel) startGame(soundOn bool) (tea.Model, tea.Cmd) {
	m.view = viewGame
	m.hoverID = ""
	m.game.SoundEffects = soundOn && m.audio != nil
	if m.audio != nil {
		m.audio.SetEnabled(m.game.SoundEffects)
	}
	// Ensure the game knows the exact terminal dimensions and starts its
	// normal Init/title lifecycle.
	_, resizeCmd := m.game.Update(tea.WindowSizeMsg{Width: m.w, Height: m.h})
	initCmd := m.game.Init()
	return m, tea.Batch(resizeCmd, initCmd)
}

func (m *MenuModel) openAudioView() {
	m.view = viewAudio
	m.audioFocus = m.defaultAudioFocus()
	m.copyNotice = ""
	m.hoverID = ""
}

func (m *MenuModel) updateLobbyKey(k string) (tea.Model, tea.Cmd) {
	const count = 4
	switch k {
	case "up", "k", "shift+tab":
		m.focus = (m.focus + count - 1) % count
	case "down", "j", "tab":
		m.focus = (m.focus + 1) % count
	case "1":
		return m.startGame(m.audio != nil && m.audio.Connected())
	case "2":
		m.openAudioView()
	case "3":
		m.view = viewAbout
		m.hoverID = ""
	case "4", "q", "esc":
		return m, tea.Quit
	case "enter", "space":
		switch m.focus {
		case 0:
			return m.startGame(m.audio != nil && m.audio.Connected())
		case 1:
			m.openAudioView()
		case 2:
			m.view = viewAbout
			m.hoverID = ""
		case 3:
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m *MenuModel) audioBrowserLink() string {
	if m.audio == nil {
		return ""
	}
	info := m.audio.PairInfo()
	return strings.TrimRight(info.PageURL, "/") + "/#pair=" + info.PairCode
}

func (m *MenuModel) copyBrowserLink(hintCtrlClick bool) tea.Cmd {
	link := m.audioBrowserLink()
	if link == "" {
		return nil
	}
	if hintCtrlClick {
		m.copyNotice = "Copied browser link — Ctrl+Click to open, or paste in browser."
		if m.ascii {
			m.copyNotice = "Copied browser link - Ctrl+Click to open, or paste in browser."
		}
	} else {
		m.copyNotice = "Copied browser link — paste in Chrome/Firefox."
		if m.ascii {
			m.copyNotice = "Copied browser link - paste in Chrome/Firefox."
		}
	}
	return tea.SetClipboard(link)
}

func (m *MenuModel) audioFocusIDs() []string {
	if m.audio != nil {
		return []string{"audio:open", "audio:copy", "audio:start", "audio:muted", "audio:back"}
	}
	return []string{"audio:start", "audio:muted", "audio:back"}
}

func (m *MenuModel) defaultAudioFocus() int {
	ids := m.audioFocusIDs()
	for i, id := range ids {
		if id == "audio:start" {
			return i
		}
	}
	return 0
}

func (m *MenuModel) focusedAudioID() string {
	ids := m.audioFocusIDs()
	if m.audioFocus < 0 || m.audioFocus >= len(ids) {
		return ids[m.defaultAudioFocus()]
	}
	return ids[m.audioFocus]
}

func (m *MenuModel) activateAudioID(id string) (tea.Model, tea.Cmd) {
	switch id {
	case "audio:open":
		return m, m.copyBrowserLink(true)
	case "audio:copy":
		return m, m.copyBrowserLink(false)
	case "audio:start":
		return m.startGame(m.audio != nil)
	case "audio:muted":
		return m.startGame(false)
	case "audio:back":
		m.view = viewLobby
		m.copyNotice = ""
		m.hoverID = ""
	}
	return m, nil
}

func (m *MenuModel) updateAudioKey(k string) (tea.Model, tea.Cmd) {
	ids := m.audioFocusIDs()
	count := len(ids)
	if m.audioFocus < 0 || m.audioFocus >= count {
		m.audioFocus = m.defaultAudioFocus()
	}
	switch k {
	case "esc", "b":
		m.view = viewLobby
		m.copyNotice = ""
		m.hoverID = ""
	case "q":
		return m, tea.Quit
	case "l", "L":
		if m.audio != nil {
			return m, m.copyBrowserLink(false)
		}
	case "up", "k", "shift+tab", "left":
		m.audioFocus = (m.audioFocus + count - 1) % count
	case "down", "j", "tab", "right":
		m.audioFocus = (m.audioFocus + 1) % count
	case "enter", "space":
		return m.activateAudioID(ids[m.audioFocus])
	}
	return m, nil
}

func clipText(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	if len(s) <= maxCols {
		return s
	}
	r := []rune(s)
	if len(r) <= maxCols {
		return s
	}
	return string(r[:maxCols])
}

func menuBoxGeometry(w, h int) (bx, by, boxW, boxH int) {
	w, h = max(20, w), max(10, h)
	boxW = min(84, max(20, w-4))
	boxH = min(24, max(10, h-2))
	bx = (w - boxW) / 2
	by = (h - boxH) / 2
	return bx, by, boxW, boxH
}

func (m *MenuModel) lobbyAudioLabel() string {
	if m.audio == nil {
		return "2. Optional local audio (Off)"
	}
	if m.audio.Connected() {
		return "2. Optional local audio (Connected)"
	}
	return "2. Optional local audio (Browser)"
}

func (m *MenuModel) skipAudioLabel() string {
	if m.ascii {
		return skipAudioASCIILabel
	}
	return skipAudioButtonLabel
}

func (m *MenuModel) computeMenuHits() []menuHit {
	w, h := max(20, m.w), max(10, m.h)
	bx, by, boxW, boxH := menuBoxGeometry(w, h)
	heroRows := 1
	if !m.ascii && boxH >= 23 {
		heroRows = 2
	}
	heroW := min(48, max(20, boxW-12))

	switch m.view {
	case viewLobby:
		if heroRows == 2 {
			playW := ui.ArcadeKeycapWidth("1. Play Midnight Royale", 2, heroW)
			audioW := ui.ArcadeKeycapWidth(m.lobbyAudioLabel(), 2, heroW)
			btnW := min(boxW-6, max(playW, audioW))
			btnX := bx + (boxW-btnW)/2

			secMinW := min(28, max(16, boxW-16))
			aboutW := ui.ArcadeKeycapWidth("3. About & controls", 1, secMinW)
			quitW := ui.ArcadeKeycapWidth("4. Quit", 1, secMinW)
			secW := min(boxW-6, max(aboutW, quitW))
			secX := bx + (boxW-secW)/2

			return []menuHit{
				{id: "lobby:0", x: btnX, y: by + 7, w: btnW, h: 2},
				{id: "lobby:1", x: btnX, y: by + 10, w: btnW, h: 2},
				{id: "lobby:2", x: secX, y: by + 14, w: secW, h: 1},
				{id: "lobby:3", x: secX, y: by + 16, w: secW, h: 1},
			}
		}
		btnW := min(boxW-6, heroW)
		btnX := bx + (boxW-btnW)/2
		return []menuHit{
			{id: "lobby:0", x: btnX, y: by + 7, w: btnW, h: 1},
			{id: "lobby:1", x: btnX, y: by + 9, w: btnW, h: 1},
			{id: "lobby:2", x: btnX, y: by + 11, w: btnW, h: 1},
			{id: "lobby:3", x: btnX, y: by + 13, w: btnW, h: 1},
		}

	case viewAudio:
		skipLbl := m.skipAudioLabel()
		skipW := ui.ArcadeKeycapWidth(skipLbl, 1, cell.PlainWidth(skipLbl)+4)
		backW := ui.ArcadeKeycapWidth(backToMenuButtonLabel, 1, cell.PlainWidth(backToMenuButtonLabel)+4)
		const secGap = 3
		secTotal := skipW + secGap + backW
		secX := bx + max(2, (boxW-secTotal)/2)

		if m.audio != nil {
			openW := ui.ArcadeKeycapWidth(openBrowserButtonLabel, heroRows, heroW)
			startW := ui.ArcadeKeycapWidth(startAudioButtonLabel, heroRows, heroW)
			btnW := min(boxW-6, max(openW, startW))
			btnX := bx + (boxW-btnW)/2
			copyW := cell.PlainWidth(copyLinkButtonLabel) + 2
			copyX := bx + (boxW-copyW)/2

			if heroRows == 2 {
				return []menuHit{
					{id: "audio:open", x: btnX, y: by + 9, w: btnW, h: 2},
					{id: "audio:copy", x: copyX, y: by + 12, w: copyW, h: 1},
					{id: "audio:start", x: btnX, y: by + 15, w: btnW, h: 2},
					{id: "audio:muted", x: secX, y: by + 19, w: skipW, h: 1},
					{id: "audio:back", x: secX + skipW + secGap, y: by + 19, w: backW, h: 1},
				}
			}
			return []menuHit{
				{id: "audio:open", x: btnX, y: by + 8, w: btnW, h: 1},
				{id: "audio:copy", x: copyX, y: by + 10, w: copyW, h: 1},
				{id: "audio:start", x: btnX, y: by + 13, w: btnW, h: 1},
				{id: "audio:muted", x: secX, y: by + 15, w: skipW, h: 1},
				{id: "audio:back", x: secX + skipW + secGap, y: by + 15, w: backW, h: 1},
			}
		}
		startW := min(boxW-6, ui.ArcadeKeycapWidth("Start Midnight Royale", heroRows, heroW))
		startX := bx + (boxW-startW)/2
		startY := by + 12
		secY := by + 16
		if heroRows == 1 {
			startY = by + 11
			secY = by + 14
		}
		return []menuHit{
			{id: "audio:start", x: startX, y: startY, w: startW, h: heroRows},
			{id: "audio:muted", x: secX, y: secY, w: skipW, h: 1},
			{id: "audio:back", x: secX + skipW + secGap, y: secY, w: backW, h: 1},
		}

	case viewAbout:
		backW := cell.PlainWidth(backToMenuButtonLabel) + 2
		backX := bx + (boxW-backW)/2
		return []menuHit{
			{id: "about:back", x: backX, y: by + boxH - 4, w: backW, h: 1},
		}
	}
	return nil
}

func (m *MenuModel) hitAt(x, y int) string {
	for _, ht := range m.computeMenuHits() {
		if x >= ht.x && x < ht.x+ht.w && y >= ht.y && y < ht.y+ht.h {
			return ht.id
		}
	}
	return ""
}

func (m *MenuModel) findHit(hits []menuHit, id string) (menuHit, bool) {
	for _, ht := range hits {
		if ht.id == id {
			return ht, true
		}
	}
	return menuHit{}, false
}

func (m *MenuModel) updateMenuClick(x, y int) (tea.Model, tea.Cmd) {
	bx, by, boxW, boxH := menuBoxGeometry(m.w, m.h)
	if x < bx || x >= bx+boxW || y < by || y >= by+boxH {
		return m, nil
	}
	if m.view == viewAbout {
		m.view = viewLobby
		m.hoverID = ""
		return m, nil
	}
	id := m.hitAt(x, y)
	if id == "" {
		return m, nil
	}
	switch m.view {
	case viewLobby:
		switch id {
		case "lobby:0":
			m.focus = 0
			return m.updateLobbyKey("enter")
		case "lobby:1":
			m.focus = 1
			return m.updateLobbyKey("enter")
		case "lobby:2":
			m.focus = 2
			return m.updateLobbyKey("enter")
		case "lobby:3":
			m.focus = 3
			return m.updateLobbyKey("enter")
		}
	case viewAudio:
		for i, fid := range m.audioFocusIDs() {
			if fid == id {
				m.audioFocus = i
				break
			}
		}
		return m.activateAudioID(id)
	}
	return m, nil
}

func (m *MenuModel) View() tea.View {
	if m.view == viewGame {
		return m.game.View()
	}
	v := tea.NewView(m.renderMenu())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeAllMotion
	v.ReportFocus = true
	v.WindowTitle = "Midnight Royale — SSH"
	return v
}

// RenderDirect implements directterm.DirectModel so Wish SSH sessions render
// directly from []cell.Cell without Canvas.String() or uv.NewStyledString().
// viewAudio (when browser audio is active) uses FallbackANSI so OSC 8
// Ctrl+Click hyperlinks are preserved cleanly over Wish SSH.
func (m *MenuModel) RenderDirect() (directterm.DirectFrame, func()) {
	if m.view == viewGame {
		return m.game.RenderDirect()
	}
	if m.view == viewAudio && m.audio != nil {
		w, h := max(20, m.w), max(10, m.h)
		return directterm.DirectFrame{
			W:            w,
			H:            h,
			Title:        "Midnight Royale — SSH",
			AltScreen:    true,
			MouseMotion:  true,
			ReportFocus:  true,
			FallbackANSI: m.renderMenu(),
		}, nil
	}
	grid, w, h := m.renderMenuCells()
	return directterm.DirectFrame{
		W:           w,
		H:           h,
		Cells:       grid,
		Title:       "Midnight Royale — SSH",
		AltScreen:   true,
		MouseMotion: true,
		ReportFocus: true,
	}, nil
}

func (m *MenuModel) applyMenuHyperlinks(out string) string {
	if m.view != viewAudio || m.audio == nil {
		return out
	}
	link := m.audioBrowserLink()
	if link == "" {
		return out
	}
	openLinked := ansi.SetHyperlink(link) + openBrowserButtonLabel + ansi.ResetHyperlink()
	urlLinked := ansi.SetHyperlink(link) + link + ansi.ResetHyperlink()
	return strings.NewReplacer(
		openBrowserButtonLabel, openLinked,
		link, urlLinked,
	).Replace(out)
}

func (m *MenuModel) renderMenu() string {
	grid, w, h := m.renderMenuCells()
	var out []byte
	for y := range h {
		if y > 0 {
			out = append(out, '\n')
		}
		out = cell.AppendANSI(out, grid[y*w:(y+1)*w])
	}
	return m.applyMenuHyperlinks(string(out))
}

func (m *MenuModel) renderMenuCells() ([]cell.Cell, int, int) {
	w, h := max(20, m.w), max(10, m.h)
	bg := cell.Hex("#0D101C")
	panel := cell.Hex("#1B1B2C")
	accent := cell.Hex("#DDB979")
	text := cell.Hex("#F3EDDE")
	muted := cell.Hex("#ABA6B7")
	good := cell.Hex("#94C9AA")

	grid := make([]cell.Cell, w*h)
	for i := range grid {
		grid[i] = cell.Cell{Rune: ' ', BG: bg}
	}
	putStyled := func(x, y int, s string, fg, b cell.Color, attr cell.Attr) {
		if y < 0 || y >= h {
			return
		}
		col := x
		for _, r := range s {
			if col >= 0 && col < w {
				grid[y*w+col] = cell.Cell{Rune: r, FG: fg, BG: b, Attr: attr}
			}
			col++
		}
	}
	putText := func(x, y int, s string, fg, b cell.Color, bold bool) {
		var attr cell.Attr
		if bold {
			attr = cell.Bold
		}
		putStyled(x, y, s, fg, b, attr)
	}
	centerInBox := func(bx, boxW, y int, s string, fg, b cell.Color, bold bool) {
		clipped := clipText(s, boxW-4)
		x := bx + max(2, (boxW-cell.PlainWidth(clipped))/2)
		putText(x, y, clipped, fg, b, bold)
	}

	// Shared Deluxe Paint / Amiga midnight Bayer diagonal wallpaper behind the modal.
	ui.DrawBayerWallpaper(grid, w, h, 0, h-1, m.ascii)

	bx, by, boxW, boxH := menuBoxGeometry(w, h)
	// Shared riveted mahogany & antique-brass modal frame with obsidian drop shadow.
	ui.DrawAmigaBox(grid, w, h, bx, by, boxW, boxH, m.ascii)

	sep := "·"
	star := "✦"
	if m.ascii {
		sep = "-"
		star = "*"
	}

	title := fmt.Sprintf("MIDNIGHT ROYALE %s  (SSH)", ui.Version)
	centerInBox(bx, boxW, by+2, title, accent, panel, true)

	hits := m.computeMenuHits()

	switch m.view {
	case viewLobby:
		if m.profile != nil && m.profile.Attached() {
			snap := m.profile.Snapshot()
			nick := profile.SanitizeNicknameForRender(snap.Nickname)
			greet := star + "  Welcome back  " + star
			if nick != "" {
				greet = star + "  Welcome back, " + nick + "  " + star
			}
			centerInBox(bx, boxW, by+4, greet, good, panel, true)

			sum := profile.Summarize(snap.Data, ui.ProfileCatalog())
			beaten := 0
			totalOpp := 0
			for _, col := range sum.Collections {
				beaten += col.Recorded
				totalOpp += col.Total
			}
			sub := fmt.Sprintf("Profile ready %s %d/%d beaten %s %d/%d gallery", sep, beaten, totalOpp, sep, sum.GalleryEarned, sum.GalleryTotal)
			centerInBox(bx, boxW, by+5, sub, muted, panel, false)
		} else {
			sub := fmt.Sprintf("36 opponents %s 3 collections %s ephemeral session %s MIT open source", sep, sep, sep)
			subShort := fmt.Sprintf("36 opponents %s ephemeral session", sep)
			if m.profile != nil {
				if m.profile.Available() {
					sub = fmt.Sprintf("36 opponents %s 3 collections %s Guest play %s Optional saved profile", sep, sep, sep)
					subShort = fmt.Sprintf("Guest play %s Optional saved profile", sep)
				} else {
					sub = fmt.Sprintf("36 opponents %s 3 collections %s Saves unavailable %s Guest only", sep, sep, sep)
					subShort = fmt.Sprintf("Saves unavailable %s Guest only", sep)
				}
			}
			if cell.PlainWidth(sub) > boxW-4 {
				sub = subShort
			}
			centerInBox(bx, boxW, by+4, sub, muted, panel, false)
			if m.profileNotice != "" {
				centerInBox(bx, boxW, by+5, m.profileNotice, accent, panel, false)
			}
		}

		items := []struct {
			id    string
			label string
			style ui.ArcadeKeyStyle
		}{
			{"lobby:0", "1. Play Midnight Royale", ui.ArcadeKeyEmerald},
			{"lobby:1", m.lobbyAudioLabel(), ui.ArcadeKeyGold},
			{"lobby:2", "3. About & controls", ui.ArcadeKeySlate},
			{"lobby:3", "4. Quit", ui.ArcadeKeySlate},
		}
		for i, it := range items {
			ht, ok := m.findHit(hits, it.id)
			if !ok {
				continue
			}
			active := i == m.focus || m.hoverID == it.id
			ui.DrawArcadeKeycap(grid, w, h, ht.x, ht.y, clipText(it.label, max(8, ht.w-4)), it.style, active, ht.h, ht.w, m.ascii)
		}

		audioNote := "SSH is text-only: play muted, or enable Browser audio in option 2."
		if m.audio == nil {
			audioNote = "Audio bridge is off on this server — play directly with sound off."
			if m.ascii {
				audioNote = "Audio bridge is off on this server - play directly with sound off."
			}
		}
		if boxH >= 23 && cell.PlainWidth(audioNote) <= boxW-4 {
			centerInBox(bx, boxW, by+19, audioNote, muted, panel, false)
		}
		hint := fmt.Sprintf("Up/Down: Choose %s Enter: Select %s Q: Quit", sep, sep)
		if cell.PlainWidth(hint) <= boxW-4 {
			centerInBox(bx, boxW, by+boxH-3, hint, muted, panel, false)
		}

	case viewAudio:
		focusedID := m.focusedAudioID()
		if m.audio == nil {
			centerInBox(bx, boxW, by+4, fmt.Sprintf("BROWSER AUDIO  %s  Disabled on this server", sep), muted, panel, true)
			centerInBox(bx, boxW, by+7, "Audio bridge is disabled on this server.", muted, panel, false)
			centerInBox(bx, boxW, by+8, "You can play Midnight Royale directly with sound off.", text, panel, false)

			if ht, ok := m.findHit(hits, "audio:start"); ok {
				active := focusedID == "audio:start" || m.hoverID == "audio:start"
				ui.DrawArcadeKeycap(grid, w, h, ht.x, ht.y, "Start Midnight Royale", ui.ArcadeKeyEmerald, active, ht.h, ht.w, m.ascii)
			}
		} else {
			info := m.audio.PairInfo()
			status := fmt.Sprintf("BROWSER AUDIO  %s  Waiting for browser", sep)
			statusColor := accent
			if info.ClientConnected {
				status = fmt.Sprintf("BROWSER AUDIO  %s  Connected", sep)
				statusColor = good
			}
			centerInBox(bx, boxW, by+4, status, statusColor, panel, true)
			centerInBox(bx, boxW, by+6, "Open Browser audio, then start playing.", text, panel, false)
			centerInBox(bx, boxW, by+7, fmt.Sprintf("Pair code: %s", info.PairCode), accent, panel, true)

			if ht, ok := m.findHit(hits, "audio:open"); ok {
				active := focusedID == "audio:open" || m.hoverID == "audio:open"
				ui.DrawArcadeKeycap(grid, w, h, ht.x, ht.y, openBrowserButtonLabel, ui.ArcadeKeyGold, active, ht.h, ht.w, m.ascii)
			}
			if ht, ok := m.findHit(hits, "audio:copy"); ok {
				active := focusedID == "audio:copy" || m.hoverID == "audio:copy"
				ui.DrawAmigaButton(grid, w, h, ht.x, ht.y, copyLinkButtonLabel, active, m.ascii)
			}

			noticeY := by + 13
			if boxH < 23 {
				noticeY = by + 11
			}
			if m.copyNotice != "" {
				centerInBox(bx, boxW, noticeY, m.copyNotice, good, panel, true)
			} else {
				browserLink := clipText(m.audioBrowserLink(), boxW-8)
				lx := bx + max(2, (boxW-cell.PlainWidth(browserLink))/2)
				putStyled(lx, noticeY, browserLink, muted, panel, cell.Underline)
			}

			if ht, ok := m.findHit(hits, "audio:start"); ok {
				active := focusedID == "audio:start" || m.hoverID == "audio:start"
				ui.DrawArcadeKeycap(grid, w, h, ht.x, ht.y, startAudioButtonLabel, ui.ArcadeKeyEmerald, active, ht.h, ht.w, m.ascii)
			}
		}

		if ht, ok := m.findHit(hits, "audio:muted"); ok {
			active := focusedID == "audio:muted" || m.hoverID == "audio:muted"
			ui.DrawArcadeKeycap(grid, w, h, ht.x, ht.y, m.skipAudioLabel(), ui.ArcadeKeySlate, active, 1, ht.w, m.ascii)
		}
		if ht, ok := m.findHit(hits, "audio:back"); ok {
			active := focusedID == "audio:back" || m.hoverID == "audio:back"
			ui.DrawArcadeKeycap(grid, w, h, ht.x, ht.y, backToMenuButtonLabel, ui.ArcadeKeySlate, active, 1, ht.w, m.ascii)
		}

		hint := fmt.Sprintf("Up/Down: Choose %s L: Copy link %s Enter: Select %s Esc: Back", sep, sep, sep)
		if m.audio == nil {
			hint = fmt.Sprintf("Up/Down: Choose %s Enter: Select %s Esc: Back", sep, sep)
		}
		if cell.PlainWidth(hint) > boxW-4 {
			hint = fmt.Sprintf("L: Copy link %s Enter: Select %s Esc: Back", sep, sep)
		}
		if cell.PlainWidth(hint) <= boxW-4 {
			centerInBox(bx, boxW, by+boxH-3, hint, muted, panel, false)
		}

	case viewAbout:
		centerInBox(bx, boxW, by+4, "ABOUT & AUDIO OPTIONS", accent, panel, true)
		lines := []string{
			"Midnight Royale is free and open source (MIT license).",
			"All 36 opponents, 3 collections, and 180 scenes — in-memory SSH session.",
			"",
			"Audio over SSH (optional — gameplay works muted by default):",
			"  Browser audio — zero install; open link in option 2 & click Enable.",
			"  Caches ~1.5 MB locally once. For offline audio, install desktop build.",
			"",
			"Terminal: 100 x 35 min (104 x 40+ TrueColor recommended).",
			fmt.Sprintf("Controls: Arrows/Tab navigate %s Enter confirm %s Space cards", sep, sep),
			fmt.Sprintf("          P pause %s F1/? help %s Q quit", sep, sep),
		}
		for i, ln := range lines {
			if m.ascii {
				ln = strings.ReplaceAll(ln, "—", "-")
			}
			putText(bx+4, by+6+i, clipText(ln, boxW-8), text, panel, false)
		}
		if ht, ok := m.findHit(hits, "about:back"); ok {
			ui.DrawAmigaButton(grid, w, h, ht.x, ht.y, backToMenuButtonLabel, true || m.hoverID == "about:back", m.ascii)
		}
		centerInBox(bx, boxW, by+boxH-2, "Press Enter or Esc to return to the menu", muted, panel, false)
	}

	return grid, w, h
}

// filterSessionMsg combines Wish's SuspendMsg->ResumeMsg filter, terminal size
// clamping BEFORE Bubble Tea allocates frame buffers, and unchanged-hover
// suppression for both direct *ui.Model and wrapped *MenuModel.
func filterSessionMsg(maxW, maxH int) func(tea.Model, tea.Msg) tea.Msg {
	return func(model tea.Model, msg tea.Msg) tea.Msg {
		switch v := msg.(type) {
		case tea.SuspendMsg:
			return tea.ResumeMsg{}
		case tea.WindowSizeMsg:
			w, h := v.Width, v.Height
			if w < 1 {
				w = 1
			}
			if h < 1 {
				h = 1
			}
			if maxW > 0 && w > maxW {
				w = maxW
			}
			if maxH > 0 && h > maxH {
				h = maxH
			}
			return tea.WindowSizeMsg{Width: w, Height: h}
		case tea.MouseMotionMsg:
			if mm, ok := model.(*MenuModel); ok {
				if mm.view == viewGame {
					return ui.FilterUnchangedHover(mm.game, msg)
				}
				if mm.hitAt(v.Mouse().X, v.Mouse().Y) == mm.hoverID {
					return nil
				}
				return msg
			}
			return ui.FilterUnchangedHover(model, msg)
		}
		return msg
	}
}
