package sshserver

import (
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"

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
			}
			return m, nil
		}
	case tea.MouseClickMsg:
		if v.Mouse().Button == tea.MouseLeft {
			return m.updateMenuClick(v.Mouse().X, v.Mouse().Y)
		}
	}
	return m, nil
}

func (m *MenuModel) startGame(soundOn bool) (tea.Model, tea.Cmd) {
	m.view = viewGame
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
		m.view = viewAudio
		m.audioFocus = 0
		m.copyNotice = ""
	case "3":
		m.view = viewAbout
	case "4", "q", "esc":
		return m, tea.Quit
	case "enter", "space":
		switch m.focus {
		case 0:
			return m.startGame(m.audio != nil && m.audio.Connected())
		case 1:
			m.view = viewAudio
			m.audioFocus = 0
			m.copyNotice = ""
		case 2:
			m.view = viewAbout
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

func (m *MenuModel) copyBrowserLink() tea.Cmd {
	link := m.audioBrowserLink()
	if link == "" {
		return nil
	}
	m.copyNotice = "Copied browser link — paste in Chrome/Firefox."
	return tea.SetClipboard(link)
}

func (m *MenuModel) updateAudioKey(k string) (tea.Model, tea.Cmd) {
	// Focus order:
	//   0: Start Midnight Royale (with audio)
	//   1: Skip audio — play muted
	//   2: Back to menu
	//   3: Copy browser link (when audio enabled)
	count := 3
	if m.audio != nil {
		count = 4
	}
	switch k {
	case "esc", "b":
		m.view = viewLobby
		m.copyNotice = ""
	case "q":
		return m, tea.Quit
	case "l", "L":
		if m.audio != nil {
			return m, m.copyBrowserLink()
		}
	case "up", "k", "shift+tab":
		m.audioFocus = (m.audioFocus + count - 1) % count
	case "down", "j", "tab":
		m.audioFocus = (m.audioFocus + 1) % count
	case "enter", "space":
		switch m.audioFocus {
		case 0:
			return m.startGame(m.audio != nil)
		case 1:
			return m.startGame(false)
		case 2:
			m.view = viewLobby
			m.copyNotice = ""
		case 3:
			return m, m.copyBrowserLink()
		}
	}
	return m, nil
}

const copyLinkLabel = " [ Copy link (L) ] "

func copyButtonX(bx, boxW int) int {
	return bx + max(4, boxW-len(copyLinkLabel)-4)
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
	boxH = min(22, max(10, h-2))
	bx = (w - boxW) / 2
	by = (h - boxH) / 2
	return bx, by, boxW, boxH
}

func (m *MenuModel) updateMenuClick(x, y int) (tea.Model, tea.Cmd) {
	bx, by, boxW, _ := menuBoxGeometry(m.w, m.h)
	if x < bx || x >= bx+boxW {
		return m, nil
	}
	if m.view == viewLobby {
		for i := range 4 {
			if y == by+7+i*2 {
				m.focus = i
				return m.updateLobbyKey("enter")
			}
		}
	} else if m.view == viewAudio {
		if m.audio != nil {
			btnX := copyButtonX(bx, boxW)
			if y == by+8 && x >= btnX && x < btnX+len(copyLinkLabel) {
				m.audioFocus = 3
				return m, m.copyBrowserLink()
			}
		}
		for i := range 3 {
			if y == by+14+i*2 {
				m.audioFocus = i
				return m.updateAudioKey("enter")
			}
		}
	} else if m.view == viewAbout {
		m.view = viewLobby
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
func (m *MenuModel) RenderDirect() (directterm.DirectFrame, func()) {
	if m.view == viewGame {
		return m.game.RenderDirect()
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

func (m *MenuModel) renderMenu() string {
	grid, w, h := m.renderMenuCells()
	var out []byte
	for y := range h {
		if y > 0 {
			out = append(out, '\n')
		}
		out = cell.AppendANSI(out, grid[y*w:(y+1)*w])
	}
	return string(out)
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
	fillRect := func(x, y, rw, rh int, b cell.Color) {
		for yy := max(0, y); yy < min(h, y+rh); yy++ {
			for xx := max(0, x); xx < min(w, x+rw); xx++ {
				grid[yy*w+xx] = cell.Cell{Rune: ' ', BG: b}
			}
		}
	}

	bx, by, boxW, boxH := menuBoxGeometry(w, h)

	fillRect(bx, by, boxW, boxH, panel)
	tl, tr, bl, br, hz, vt := "╭", "╮", "╰", "╯", "─", "│"
	if m.ascii {
		tl, tr, bl, br, hz, vt = "+", "+", "+", "+", "-", "|"
	}
	putText(bx, by, tl+strings.Repeat(hz, max(0, boxW-2))+tr, accent, panel, false)
	putText(bx, by+boxH-1, bl+strings.Repeat(hz, max(0, boxW-2))+br, accent, panel, false)
	for yy := by + 1; yy < by+boxH-1; yy++ {
		putText(bx, yy, vt, accent, panel, false)
		putText(bx+boxW-1, yy, vt, accent, panel, false)
	}

	title := fmt.Sprintf("MIDNIGHT ROYALE %s  (SSH)", ui.Version)
	putText(bx+max(2, (boxW-len(title))/2), by+2, title, accent, panel, true)

	switch m.view {
	case viewLobby:
		if m.profile != nil && m.profile.Attached() {
			snap := m.profile.Snapshot()
			nick := profile.SanitizeNicknameForRender(snap.Nickname)
			star := "✦"
			sep := "·"
			if m.ascii {
				star = "*"
				sep = "-"
			}
			greet := star + "  Welcome back  " + star
			if nick != "" {
				greet = star + "  Welcome back, " + nick + "  " + star
			}
			putText(bx+max(2, (boxW-len([]rune(greet)))/2), by+4, clipText(greet, boxW-4), good, panel, true)

			sum := profile.Summarize(snap.Data, ui.ProfileCatalog())
			beaten := 0
			totalOpp := 0
			for _, col := range sum.Collections {
				beaten += col.Recorded
				totalOpp += col.Total
			}
			sub := fmt.Sprintf("Profile ready %s %d/%d beaten %s %d/%d gallery", sep, beaten, totalOpp, sep, sum.GalleryEarned, sum.GalleryTotal)
			putText(bx+max(2, (boxW-len([]rune(sub)))/2), by+5, clipText(sub, boxW-4), muted, panel, false)
		} else {
			sub := "36 opponents · 3 collections · ephemeral session · MIT open source"
			subShort := "36 opponents · ephemeral session"
			if m.profile != nil {
				if m.profile.Available() {
					sub = "36 opponents · 3 collections · Guest play · Optional saved profile"
					subShort = "Guest play · Optional saved profile"
				} else {
					sub = "36 opponents · 3 collections · Saves unavailable · Guest only"
					subShort = "Saves unavailable · Guest only"
				}
			}
			if len(sub) > boxW-4 {
				sub = subShort
			}
			putText(bx+max(2, (boxW-len(sub))/2), by+4, sub, muted, panel, false)
			if m.profileNotice != "" {
				putText(bx+max(2, (boxW-len([]rune(m.profileNotice)))/2), by+5, clipText(m.profileNotice, boxW-4), accent, panel, false)
			}
		}

		audioLabel := "2. Optional local audio (Off)"
		if m.audio != nil {
			if m.audio.Connected() {
				audioLabel = "2. Optional local audio (Connected)"
			} else {
				audioLabel = "2. Optional local audio (Browser)"
			}
		}
		items := []string{
			"1. Play Midnight Royale",
			audioLabel,
			"3. About & controls",
			"4. Quit",
		}
		for i, label := range items {
			fg, b := text, panel
			prefix := "  "
			if i == m.focus {
				fg, b = bg, accent
				prefix = "> "
			}
			line := " " + prefix + label + " "
			if len(line) > boxW-6 {
				line = line[:boxW-6]
			}
			putText(bx+4, by+7+i*2, line, fg, b, i == m.focus)
		}
		audioNote := "SSH is text-only: play muted, or enable Browser audio in option 2."
		if m.audio == nil {
			audioNote = "Audio bridge is off on this server — play directly with sound off."
		}
		if len(audioNote) <= boxW-4 {
			putText(bx+max(2, (boxW-len(audioNote))/2), by+16, audioNote, muted, panel, false)
		}
		hint := "Up/Down: Choose · Enter: Select · Q: Quit"
		if len(hint) <= boxW-4 {
			putText(bx+max(2, (boxW-len(hint))/2), by+boxH-2, hint, muted, panel, false)
		}

	case viewAudio:
		if m.audio == nil {
			putText(bx+4, by+4, "OPTIONAL LOCAL AUDIO  ·  Disabled on this server", muted, panel, true)
			putText(bx+4, by+6, "Audio bridge is disabled on this server.", muted, panel, false)
			putText(bx+4, by+7, "You can play Midnight Royale directly with sound off.", text, panel, false)
		} else {
			info := m.audio.PairInfo()
			status := "OPTIONAL LOCAL AUDIO  ·  Waiting (sound stays off until paired)"
			statusColor := accent
			if info.ClientConnected {
				status = "OPTIONAL LOCAL AUDIO  ·  Connected"
				statusColor = good
			}
			putText(bx+4, by+4, clipText(status, boxW-8), statusColor, panel, true)
			putText(bx+4, by+6, clipText(fmt.Sprintf("One-time pair code:  %s  (valid for this SSH session)", info.PairCode), boxW-8), accent, panel, true)

			btnX := copyButtonX(bx, boxW)
			maxLeft := max(10, btnX-(bx+4)-2)

			sizeMB := float64(info.TotalPackBytes) / 1_000_000
			if sizeMB <= 0 {
				sizeMB = 1.5
			}
			putText(bx+4, by+8, clipText(fmt.Sprintf("Browser audio (zero install, ~%.1f MB cached once):", sizeMB), maxLeft), text, panel, true)
			linkFg, linkBG := accent, panel
			if m.audioFocus == 3 {
				linkFg, linkBG = bg, accent
			}
			putText(btnX, by+8, copyLinkLabel, linkFg, linkBG, true)
			browserLink := m.audioBrowserLink()
			putStyled(bx+4, by+9, clipText(browserLink, boxW-8), accent, panel, cell.Underline)
			putText(bx+4, by+11, clipText("Keep the browser tab open while playing. No game state leaves SSH.", boxW-8), muted, panel, false)
		}
		choices := []string{
			"Start Midnight Royale (with audio)",
			"Skip audio — play muted",
			"Back to menu",
		}
		for i, label := range choices {
			fg, b := text, panel
			prefix := "  "
			if i == m.audioFocus {
				fg, b = bg, accent
				prefix = "> "
			}
			putText(bx+4, by+14+i*2, " "+prefix+label+" ", fg, b, i == m.audioFocus)
		}
		if m.copyNotice != "" {
			putText(bx+4, by+19, clipText(m.copyNotice, boxW-8), good, panel, true)
		}
		hint := "Up/Down: Choose · L: Copy link · Enter: Select · Esc: Back"
		if len(hint) > boxW-4 {
			hint = "L: Copy link · Enter: Select · Esc: Back"
		}
		if len(hint) <= boxW-4 {
			putText(bx+max(2, (boxW-len(hint))/2), by+boxH-2, hint, muted, panel, false)
		}

	case viewAbout:
		putText(bx+4, by+4, "ABOUT & AUDIO OPTIONS", accent, panel, true)
		lines := []string{
			"Midnight Royale is free and open source (MIT license).",
			"All 36 opponents, 3 collections, and 180 scenes — in-memory SSH session.",
			"",
			"Audio over SSH (optional — gameplay works muted by default):",
			"  Browser audio — zero install; open link in option 2 & click Enable.",
			"  Caches ~1.5 MB locally once. For offline audio, install desktop build.",
			"",
			"Terminal: 100 x 35 min (104 x 40+ TrueColor recommended).",
			"Controls: Arrows/Tab navigate · Enter confirm · Space cards",
			"          P pause · F1/? help · Q quit",
		}
		for i, ln := range lines {
			putText(bx+4, by+6+i, clipText(ln, boxW-8), text, panel, false)
		}
		putText(bx+4, by+boxH-2, "Press Enter or Esc to return to the menu", accent, panel, true)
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
			if mm, ok := model.(*MenuModel); ok && mm.view == viewGame {
				return ui.FilterUnchangedHover(mm.game, msg)
			}
			return ui.FilterUnchangedHover(model, msg)
		}
		return msg
	}
}
