package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"midnight-royale/internal/cell"
	"midnight-royale/internal/profile"
)

const (
	profileOpTimeout      = 2 * time.Second
	profileRevealQuietGap = 250 * time.Millisecond
)

type profileView uint8

const (
	profileViewStart profileView = iota
	profileViewReady
	profileViewEnterID
	profileViewMergeConfirm
	profileViewSummary
	profileViewNickname
	profileViewOffline
)

type profileReturnState struct {
	screen                    string
	collection                CollectionID
	selected                  int
	selectFocus               int
	selectActionFocus         int
	collectionProfileFocus    bool
	collectionHighScoresFocus bool
}

type profileState struct {
	view             profileView
	focus            int
	ret              profileReturnState
	selectionUpdated bool
	input            string // raw text input buffer (masked for IDs, cleared on blur/close)
	errMsg           string
	infoMsg          string
	revealedCode     string // shown on Ready / Show ID; cleared immediately on dismiss/close
	fromCreate       bool   // true when profileViewReady follows Create Profile
	revealBlocked    bool
	revealAt         time.Time

	mergeToken       string
	mergeNickname    string
	mergeGuestWins   int
	mergeGuestImages int
}

// profileOpResultMsg supports asynchronous profile operations with strict
// generation matching so delayed replies can never mutate a closed or switched
// profile session.
type profileOpResultMsg struct {
	Gen uint64
	Fn  func(*Model)
}

func (m *Model) selectProfileFocus() int {
	return len(m.selectButtons()) + 1
}

func (m *Model) profileAvailableOnScreen() bool {
	return m.Profile != nil && !m.adultContentPending && (m.Screen == "collection" || m.Screen == "select")
}

func (m *Model) desktopSync() (profile.DesktopSyncSession, bool) {
	if m.Config.Hosted || m.Profile == nil {
		return nil, false
	}
	ds, ok := m.Profile.(profile.DesktopSyncSession)
	return ds, ok
}

func (m *Model) profileSSHHost() string {
	if ds, ok := m.desktopSync(); ok {
		return displayServerHost(ds.DesktopSyncState().ServerURL)
	}
	return profile.DefaultSSHHost
}

func displayServerHost(rawURL string) string {
	u := strings.TrimSpace(rawURL)
	u = strings.TrimPrefix(u, "https://")
	u = strings.TrimPrefix(u, "http://")
	if idx := strings.IndexByte(u, '/'); idx >= 0 {
		u = u[:idx]
	}
	if u == "" {
		return profile.DefaultSSHHost
	}
	return u
}

func (m *Model) profileHeaderLabel() string {
	if m.Profile == nil {
		return ""
	}
	sep := m.sym("·", "-")
	if ds, ok := m.desktopSync(); ok {
		st := ds.DesktopSyncState()
		if st.OfflineLocked {
			return "P Profile " + sep + " Offline"
		}
		if !st.SyncEnabled {
			return "P Profile " + sep + " Local"
		}
		nick := profile.SanitizeNicknameForRender(m.Profile.Snapshot().Nickname)
		if nick != "" {
			return "P Profile " + sep + " " + nick
		}
		return "P Profile " + sep + " Synced"
	}
	if !m.Profile.Available() {
		return "Saves unavailable " + sep + " Guest only"
	}
	if !m.Profile.Attached() {
		return "P Profile " + sep + " Guest"
	}
	nick := profile.SanitizeNicknameForRender(m.Profile.Snapshot().Nickname)
	if nick != "" {
		return "P Profile " + sep + " " + nick
	}
	return "P Profile " + sep + " Saved"
}

func (m *Model) profileHeaderFocused() bool {
	if m.Modal != "" || m.Profile == nil {
		return false
	}
	if m.Screen == "collection" {
		return m.CollectionProfileFocus
	}
	if m.Screen == "select" {
		return m.SelectFocus == m.selectProfileFocus()
	}
	return false
}

func (m *Model) renderHeaderProfileButton(c *Canvas, t Theme) {
	if !m.profileAvailableOnScreen() {
		return
	}
	label := m.profileHeaderLabel()
	if label == "" {
		return
	}
	btnW := cell.PlainWidth(label) + 2
	x := (m.W - btnW) / 2
	leftLimit := len(" MIDNIGHT ROYALE") + 1
	rightLimit := m.W - 2
	if ctx := m.headerContext(); ctx != "" {
		rightLimit = m.W - cell.PlainWidth(ctx) - 3
	}
	if x < leftLimit {
		x = leftLimit
	}
	if x+btnW > rightLimit {
		return
	}
	c.button(x, 0, label, "profile", m.profileHeaderFocused(), t)
}

func (m *Model) openProfile() {
	if !m.profileAvailableOnScreen() {
		return
	}
	m.profileOpGen++
	m.profileBanner = ""
	m.profile = profileState{
		ret: profileReturnState{
			screen:                    m.Screen,
			collection:                m.SelectedCollection,
			selected:                  m.Selected,
			selectFocus:               m.SelectFocus,
			selectActionFocus:         m.SelectActionFocus,
			collectionProfileFocus:    m.CollectionProfileFocus,
			collectionHighScoresFocus: m.CollectionHighScoresFocus,
		},
	}
	if ds, ok := m.desktopSync(); ok {
		st := ds.DesktopSyncState()
		switch {
		case st.OfflineLocked:
			m.profile.view = profileViewOffline
		case st.SyncEnabled:
			m.profile.view = profileViewSummary
		default:
			m.profile.view = profileViewStart
		}
		m.openModal("profile")
		return
	}
	switch {
	case !m.Profile.Available():
		m.profile.view = profileViewOffline
	case m.Profile.Attached():
		m.profile.view = profileViewSummary
	default:
		m.profile.view = profileViewStart
	}
	m.openModal("profile")
}

// closeProfile exits the Profile modal, clearing every temporary secret/input,
// cancelling any uncommitted reservation, and restoring the originating screen,
// selection, and focus unless keepSelection is true.
func (m *Model) closeProfile(keepSelection bool) {
	m.cancelPendingProfileOps()
	ret := m.profile.ret
	keep := keepSelection || m.profile.selectionUpdated
	m.clearProfileState()
	m.profileOpGen++
	m.Modal = ""
	m.ModalFocus = 0
	if ret.screen != "" {
		m.Screen = ret.screen
		if !keep {
			m.SelectedCollection = ret.collection
			m.Selected = ret.selected
		}
		m.SelectFocus = ret.selectFocus
		m.SelectActionFocus = ret.selectActionFocus
		m.CollectionProfileFocus = ret.collectionProfileFocus
		m.CollectionHighScoresFocus = ret.collectionHighScoresFocus
	}
	m.clearPointer()
}

func (m *Model) cancelPendingProfileOps() {
	if m.Profile == nil {
		return
	}
	if m.profile.mergeToken != "" {
		ctx, cancel := context.WithTimeout(context.Background(), profileOpTimeout)
		defer cancel()
		_ = m.Profile.CancelRestore(ctx, m.profile.mergeToken)
		m.profile.mergeToken = ""
	}
}

func (m *Model) clearProfileState() {
	m.profile = profileState{}
}

// clearProfileSensitiveInput wipes temporary form input on blur/disconnect so
// pasted IDs never linger in memory.
func (m *Model) clearProfileSensitiveInput() {
	if m.Modal != "profile" {
		return
	}
	switch m.profile.view {
	case profileViewStart, profileViewEnterID, profileViewNickname:
		m.profile.input = ""
	}
}

func (m *Model) profileHasTextInput() bool {
	switch m.profile.view {
	case profileViewStart, profileViewEnterID, profileViewNickname:
		return true
	default:
		return false
	}
}

func (m *Model) profileTextInputActive() bool {
	return m.Modal == "profile" && m.profileHasTextInput() && m.profile.focus == 0
}

func (m *Model) profileMaskedInput() bool {
	return m.profile.view == profileViewEnterID
}

func (m *Model) profileButtons() []pauseItem {
	switch m.profile.view {
	case profileViewOffline:
		var btns []pauseItem
		if ds, ok := m.desktopSync(); ok && ds.DesktopSyncState().HasSavedCode {
			btns = append(btns, pauseItem{"profile:show-id", "Show ID"})
		}
		btns = append(btns, pauseItem{"profile:back", "Back"})
		return btns

	case profileViewStart:
		btns := []pauseItem{
			{"profile:create-submit", "Create Profile"},
		}
		if ds, ok := m.desktopSync(); ok && ds.DesktopSyncState().HasSavedCode {
			btns = append(btns, pauseItem{"profile:desktop-reconnect", "Reconnect"})
		}
		btns = append(btns,
			pauseItem{"profile:enter-start", "Enter Profile ID"},
			pauseItem{"profile:back", "Back"},
		)
		return btns

	case profileViewReady:
		doneLabel := "Back"
		doneID := "profile:back-sub"
		if m.profile.fromCreate {
			doneLabel = "Done"
			doneID = "profile:ready-done"
		}
		return []pauseItem{
			{"profile:copy-ssh", "Copy SSH"},
			{"profile:copy-id", "Copy ID"},
			{doneID, doneLabel},
		}

	case profileViewEnterID:
		return []pauseItem{
			{"profile:enter-submit", "Continue"},
			{"profile:back-sub", "Back"},
		}

	case profileViewMergeConfirm:
		return []pauseItem{
			{"profile:merge-confirm", "Add & Continue"},
			{"profile:merge-cancel", "Cancel"},
		}

	case profileViewSummary:
		var btns []pauseItem
		if m.Profile != nil && m.Profile.LocalSaveCode() != "" {
			btns = append(btns,
				pauseItem{"profile:copy-ssh", "Copy SSH"},
				pauseItem{"profile:show-id", "Show ID"},
			)
		}
		visLabel := "High scores: Private"
		if m.Profile != nil && m.Profile.Snapshot().Public {
			visLabel = "High scores: Public"
		}
		btns = append(btns,
			pauseItem{"profile:toggle-visibility", visLabel},
			pauseItem{"profile:nickname-start", "Nickname"},
			pauseItem{"profile:enter-start", "Switch Profile"},
			pauseItem{"profile:back", "Back"},
		)
		return btns

	case profileViewNickname:
		return []pauseItem{
			{"profile:nickname-save", "Save"},
			{"profile:back-sub", "Back"},
		}
	}
	return nil
}

func (m *Model) profileFocusCount() int {
	n := len(m.profileButtons())
	if m.profileHasTextInput() {
		n++
	}
	return n
}

func (m *Model) profileButtonIndex() int {
	if m.profileHasTextInput() {
		return m.profile.focus - 1
	}
	return m.profile.focus
}

// profileKeyPress processes a key event while the Profile modal is active,
// bypassing global navigation shortcuts while a text field is focused.
func (m *Model) profileKeyPress(msg tea.KeyPressMsg) {
	if m.Modal != "profile" {
		return
	}
	k := msg.String()
	repeat := msg.IsRepeat

	if k == "esc" {
		if !repeat {
			m.profileHandleEsc()
		}
		return
	}

	if m.profileTextInputActive() {
		switch k {
		case "tab", "down":
			m.profile.focus = 1
			return
		case "shift+tab", "up":
			count := m.profileFocusCount()
			if count > 1 {
				m.profile.focus = count - 1
			}
			return
		case "enter":
			if !repeat {
				m.profileSubmitPrimaryFromInput()
			}
			return
		case "backspace":
			if len(m.profile.input) > 0 {
				m.profile.input = m.profile.input[:len(m.profile.input)-1]
				m.profile.errMsg = ""
			}
			return
		default:
			if msg.Text != "" {
				m.profileAppendInput(msg.Text)
				return
			}
			if len(k) == 1 && k[0] >= 0x20 && k[0] <= 0x7e {
				m.profileAppendInput(k)
				return
			}
			return
		}
	}

	count := m.profileFocusCount()
	if count == 0 {
		return
	}
	switch k {
	case "c", "C":
		if repeat {
			return
		}
		if m.profile.view == profileViewReady || m.profile.view == profileViewSummary {
			m.profile.revealBlocked = false
			m.profileActivate("profile:copy-ssh")
		}
	case "tab", "right", "down":
		m.profile.revealBlocked = false
		m.profile.focus = (m.profile.focus + 1) % count
	case "shift+tab", "left", "up":
		m.profile.revealBlocked = false
		m.profile.focus = (m.profile.focus + count - 1) % count
	case "enter", "space":
		if m.profile.revealBlocked {
			now := m.now()
			if !m.profile.revealAt.IsZero() && now.Sub(m.profile.revealAt) >= profileRevealQuietGap {
				m.profile.revealBlocked = false
			} else {
				m.profile.revealAt = now
				return
			}
		}
		btns := m.profileButtons()
		idx := m.profileButtonIndex()
		if idx >= 0 && idx < len(btns) {
			m.profileActivate(btns[idx].id)
		}
	}
}

// profilePaste handles bracketed-paste messages inside the Profile modal.
func (m *Model) profilePaste(content string) {
	if m.Modal != "profile" || !m.profileHasTextInput() {
		return
	}
	m.profile.focus = 0
	m.profileAppendInput(content)
}

func (m *Model) profileAppendInput(s string) {
	m.profile.errMsg = ""
	if s == "" {
		return
	}
	if strings.ContainsAny(s, "\r\n") {
		m.profile.errMsg = "Single-line input only."
		return
	}
	if m.profileMaskedInput() {
		if len(s) > profile.MaxCodeInputBytes {
			m.profile.errMsg = "Input is too long for a Profile ID."
			return
		}
		// Smart paste: accept a full "ssh <id>@play.0xnorin.app" or full 16-char ID at once.
		if norm, _, err := profile.NormalizeCode(s); err == nil {
			m.profile.input = norm
			return
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == '-' || c == ' ' {
				continue
			}
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			if c < 0x20 || c > 0x7e || !strings.ContainsRune(profile.CodeAlphabet, rune(c)) {
				m.profile.errMsg = "Profile ID uses a-z and 0-9 (no i, l, o, u)."
				return
			}
		}
		var b strings.Builder
		b.WriteString(m.profile.input)
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c == '-' || c == ' ' {
				continue
			}
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			if b.Len() >= profile.CodeSymbols {
				m.profile.errMsg = fmt.Sprintf("Profile ID is %d characters.", profile.CodeSymbols)
				return
			}
			b.WriteByte(c)
		}
		m.profile.input = b.String()
		return
	}

	// Nickname input: strict ASCII validation.
	candidate := m.profile.input + s
	norm, err := profile.NormalizeNickname(candidate)
	if err != nil {
		m.profile.errMsg = "Use 1-8 characters: A-Z, 0-9, _ or - (starts with letter/digit)."
		return
	}
	m.profile.input = norm
}

func (m *Model) profileHandleEsc() {
	switch m.profile.view {
	case profileViewOffline, profileViewStart, profileViewSummary:
		m.closeProfile(false)

	case profileViewReady:
		if m.profile.fromCreate {
			m.profile.infoMsg = "Save your Profile ID first, then choose Done."
			return
		}
		m.profile.revealedCode = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		if ds, ok := m.desktopSync(); ok && ds.DesktopSyncState().OfflineLocked {
			m.profile.view = profileViewOffline
		} else {
			m.profile.view = profileViewSummary
		}
		m.profile.focus = 0

	case profileViewEnterID:
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		if m.profileIsLinked() {
			m.profile.view = profileViewSummary
		} else {
			m.profile.view = profileViewStart
		}
		m.profile.focus = 0

	case profileViewMergeConfirm:
		m.profileActivate("profile:merge-cancel")

	case profileViewNickname:
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewSummary
		m.profile.focus = 0
	}
}

func (m *Model) profileIsLinked() bool {
	if m.Profile == nil {
		return false
	}
	if ds, ok := m.desktopSync(); ok {
		return ds.DesktopSyncState().SyncEnabled
	}
	return m.Profile.Attached()
}

func (m *Model) profileSubmitPrimaryFromInput() {
	switch m.profile.view {
	case profileViewStart:
		m.profileActivate("profile:create-submit")
	case profileViewEnterID:
		m.profileActivate("profile:enter-submit")
	case profileViewNickname:
		m.profileActivate("profile:nickname-save")
	}
}

func (m *Model) profileHit(id string) bool {
	if m.Modal != "profile" || !strings.HasPrefix(id, "profile:") {
		return false
	}
	if id == "profile:input" && m.profileHasTextInput() {
		m.profile.focus = 0
		return true
	}
	if id == "profile:copy-ssh" || id == "profile:copy-id" || id == "profile:ready-done" {
		m.profile.revealBlocked = false
	}
	m.profileActivate(id)
	return true
}

func (m *Model) profileActivate(id string) {
	if m.Profile == nil {
		m.closeProfile(false)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), profileOpTimeout)
	defer cancel()

	switch id {
	case "profile:back":
		m.closeProfile(false)

	case "profile:back-sub":
		m.profileHandleEsc()

	case "profile:create-submit":
		m.profileRunCreate(ctx, m.profile.input)

	case "profile:desktop-reconnect":
		ds, ok := m.desktopSync()
		if !ok {
			return
		}
		m.profile.errMsg = ""
		snap, err := ds.ResumeDesktop(ctx, true, false)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.MergeProfileSnapshot(snap)
		m.selectProfileLastTarget(snap)
		m.profileBanner = restoredBanner(snap.Nickname)
		m.closeProfile(true)

	case "profile:copy-ssh":
		code := m.profile.revealedCode
		if code == "" {
			code = m.Profile.LocalSaveCode()
		}
		if code == "" {
			return
		}
		m.pendingClipboard = profile.SSHLoginCommand(code, m.profileSSHHost())
		m.profile.errMsg = ""
		m.profile.infoMsg = "Copied SSH login to clipboard."

	case "profile:copy-id":
		code := m.profile.revealedCode
		if code == "" {
			code = m.Profile.LocalSaveCode()
		}
		if code == "" {
			return
		}
		_, formatted, err := profile.NormalizeCode(code)
		if err != nil {
			formatted = code
		}
		m.pendingClipboard = formatted
		m.profile.errMsg = ""
		m.profile.infoMsg = "Copied Profile ID to clipboard."

	case "profile:ready-done":
		m.profile.revealedCode = ""
		m.profile.fromCreate = false
		m.profile.revealBlocked = false
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.closeProfile(true)

	case "profile:show-id":
		code := m.Profile.LocalSaveCode()
		if code == "" {
			m.profile.errMsg = "Profile ID unavailable in this session."
			return
		}
		m.profile.revealedCode = code
		m.profile.fromCreate = false
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewReady
		m.profile.focus = 0

	case "profile:enter-start":
		m.profile.view = profileViewEnterID
		m.profile.focus = 0
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:enter-submit":
		raw := m.profile.input
		m.profile.errMsg = ""
		if ds, ok := m.desktopSync(); ok {
			snap, err := ds.LinkExistingDesktop(ctx, raw, true, false)
			if err != nil {
				m.profile.errMsg = profileUserError(err)
				return
			}
			m.profile.input = ""
			m.MergeProfileSnapshot(snap)
			m.selectProfileLastTarget(snap)
			m.profileBanner = restoredBanner(snap.Nickname)
			m.closeProfile(true)
			return
		}
		if m.Profile.Attached() {
			if sw, ok := m.Profile.(profile.SwitchableSession); ok {
				snap, err := sw.SwitchCode(ctx, raw)
				if err != nil {
					m.profile.errMsg = profileUserError(err)
					return
				}
				m.profile.input = ""
				m.ApplyProfileSnapshot(snap)
				m.persistProgress()
				m.profileBanner = restoredBanner(snap.Nickname)
				m.closeProfile(true)
				return
			}
		}
		ch, err := m.Profile.PrepareRestore(ctx, raw)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.input = ""
		if ch.NeedsMerge {
			m.profile.mergeToken = ch.Token
			m.profile.mergeNickname = ch.Nickname
			m.profile.mergeGuestWins = ch.GuestWins
			m.profile.mergeGuestImages = ch.GuestImages
			m.profile.view = profileViewMergeConfirm
			m.profile.focus = 0
			return
		}
		m.ApplyProfileSnapshot(ch.Snapshot)
		m.persistProgress()
		m.profileBanner = restoredBanner(ch.Snapshot.Nickname)
		m.closeProfile(true)

	case "profile:merge-confirm":
		tok := m.profile.mergeToken
		snap, err := m.Profile.ConfirmRestore(ctx, tok)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.mergeToken = ""
		m.ApplyProfileSnapshot(snap)
		m.persistProgress()
		m.profileBanner = restoredBanner(snap.Nickname)
		m.closeProfile(true)

	case "profile:merge-cancel":
		tok := m.profile.mergeToken
		m.profile.mergeToken = ""
		_ = m.Profile.CancelRestore(ctx, tok)
		m.profile.errMsg = ""
		m.profile.infoMsg = "Guest progress kept."
		m.profile.view = profileViewStart
		m.profile.focus = 0

	case "profile:nickname-start":
		m.profile.view = profileViewNickname
		m.profile.focus = 0
		m.profile.input = profile.SanitizeNicknameForRender(m.Profile.Snapshot().Nickname)
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:nickname-save":
		if strings.TrimSpace(m.profile.input) == "" {
			m.profile.errMsg = "Enter a nickname (1-8 chars)."
			return
		}
		if _, err := m.Profile.Rename(ctx, m.profile.input); err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = "Nickname updated."
		m.profile.view = profileViewSummary
		m.profile.focus = 0

	case "profile:toggle-visibility":
		wantPublic := !m.Profile.Snapshot().Public
		snap, err := m.Profile.SetVisibility(ctx, wantPublic)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.errMsg = ""
		if snap.Public {
			m.profile.infoMsg = "High scores: Public."
		} else {
			m.profile.infoMsg = "High scores: Private."
		}
	}
}

func (m *Model) selectProfileLastTarget(snap profile.Snapshot) {
	if snap.LastCollectionID == "" {
		return
	}
	for _, col := range Collections() {
		if progressNamespace(col.ID) == snap.LastCollectionID {
			m.SelectedCollection = col.ID
			m.Selected = 0
			if snap.LastCharacterID != "" {
				if ch, ok := m.characterByID(snap.LastCharacterID); ok && ch.Collection == col.ID {
					m.Selected = m.rosterPos(ch.ID)
				}
			}
			break
		}
	}
}

func (m *Model) profileRunCreate(ctx context.Context, rawNick string) {
	m.profile.errMsg = ""
	if strings.TrimSpace(rawNick) == "" {
		m.profile.errMsg = "Enter a nickname (1-8 chars) to create a profile."
		m.profile.focus = 0
		return
	}
	nick, err := profile.NormalizeNickname(rawNick)
	if err != nil {
		m.profile.errMsg = profileUserError(err)
		m.profile.focus = 0
		return
	}
	if ds, ok := m.desktopSync(); ok {
		res, err := ds.CreateDesktop(ctx, nick, true, false)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.input = ""
		m.MergeProfileSnapshot(res.Snapshot)
		m.profile.revealedCode = res.SaveCode
		m.profile.fromCreate = true
		m.profile.revealBlocked = true
		m.profile.revealAt = m.now()
		m.profile.infoMsg = ""
		m.profile.view = profileViewReady
		m.profile.focus = 0
		return
	}
	res, err := m.Profile.Create(ctx, nick)
	if err != nil {
		m.profile.errMsg = profileUserError(err)
		return
	}
	m.profile.input = ""
	m.ApplyProfileSnapshot(res.Snapshot)
	m.persistProgress()
	m.profile.selectionUpdated = true
	m.profile.revealedCode = res.SaveCode
	m.profile.fromCreate = true
	m.profile.revealBlocked = true
	m.profile.revealAt = m.now()
	m.profile.infoMsg = ""
	m.profile.view = profileViewReady
	m.profile.focus = 0
}

func restoredBanner(nick string) string {
	clean := profile.SanitizeNicknameForRender(nick)
	if clean != "" {
		return "Welcome back, " + clean
	}
	return "Profile restored"
}

func profileUserError(err error) string {
	switch {
	case errors.Is(err, profile.ErrInvalidCode):
		return fmt.Sprintf("Enter a valid %d-char Profile ID (a-z, 0-9, no i/l/o/u).", profile.CodeSymbols)
	case errors.Is(err, profile.ErrInvalidNickname):
		return "Use 1-8 characters: A-Z, 0-9, _ or - (starts with letter/digit)."
	case errors.Is(err, profile.ErrCodeNotRecognized):
		return "Profile ID not recognized."
	case errors.Is(err, profile.ErrProfileInUse):
		return "Profile already open in another session."
	case errors.Is(err, profile.ErrRateLimited):
		return "Too many attempts. Wait a moment and try again."
	case errors.Is(err, profile.ErrSchemaUnsupported):
		return "Profile storage version is not supported."
	case errors.Is(err, profile.ErrOfflineMode):
		return "Offline mode is active (--offline / MR_OFFLINE)."
	case errors.Is(err, profile.ErrSyncDisabled):
		return "Online sync is turned off."
	case errors.Is(err, profile.ErrLocalStorage):
		return "Could not save local Profile ID."
	case errors.Is(err, profile.ErrStorageUnavailable):
		return "Could not reach server. Still playing locally."
	default:
		return "Could not complete request. Try again."
	}
}

func (m *Model) profileDrawBox(c *Canvas, x, y, w, h int, t Theme) {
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
}

type profileLine struct {
	text   string
	color  string
	bold   bool
	center bool
}

func (m *Model) profileModal(c *Canvas, t Theme) {
	c.Hits = nil
	if m.Profile == nil {
		return
	}
	pt := t
	pt.BG = t.Panel
	w := min(76, m.W-6)
	inner := w - 6

	var title string
	var lines []profileLine
	var inputLabel string
	var inputDisplay string
	hasInput := m.profileHasTextInput()

	star := m.sym("✦", "*")
	sep := m.sym("·", "-")
	dash := m.sym("—", "-")
	dots := m.sym("••••", "****")

	switch m.profile.view {
	case profileViewOffline:
		title = star + "  P R O F I L E  " + star
		if _, ok := m.desktopSync(); ok {
			lines = []profileLine{
				{text: "Offline mode — progress is saved locally.", color: t.Accent, bold: true, center: true},
			}
		} else {
			lines = []profileLine{
				{text: "Saves unavailable " + sep + " playing as Guest.", color: t.Bad, bold: true, center: true},
			}
		}

	case profileViewStart:
		title = star + "  P R O F I L E  " + star
		inputLabel = "Nickname (1-8 chars)"
		inputDisplay = m.profile.input
		lines = []profileLine{
			{text: "Set a nickname to save your gallery & scores online.", color: t.Text, center: true},
			{text: "Public High Scores: SSH Verified only.", color: t.Muted, center: true},
		}
		if ds, ok := m.desktopSync(); ok {
			if ds.DesktopSyncState().HasSavedCode {
				lines = append(lines, profileLine{text: "Saved Profile ID found on this device.", color: t.Accent, center: true})
			}
		} else {
			stats := m.Profile.GuestStats()
			if stats.HasRewards {
				summary := fmt.Sprintf("This session: %d win(s) %s %d image(s) will be saved.", stats.Wins, sep, stats.Images)
				color := t.Accent
				if stats.AtCap {
					summary = "Session reward limit reached — create your profile now."
					color = t.Bad
				}
				lines = append(lines, profileLine{text: summary, color: color, center: true})
			}
		}

	case profileViewReady:
		if m.profile.fromCreate {
			title = star + "  P R O F I L E   R E A D Y  " + star
		} else {
			title = star + "  Y O U R   P R O F I L E   I D  " + star
		}
		idStr := m.profile.revealedCode
		if _, formatted, err := profile.NormalizeCode(idStr); err == nil {
			idStr = formatted
		}
		sshCmd := profile.SSHLoginCommand(idStr, m.profileSSHHost())
		idRow := fmt.Sprintf("Profile ID:  %-*s", len(sshCmd), idStr)
		sshRow := "SSH Login:   " + sshCmd
		lines = []profileLine{
			{text: idRow, color: t.Accent, bold: true, center: true},
			{text: sshRow, color: t.Accent, bold: true, center: true},
			{},
			{text: "Save your ID — use it on SSH or in the desktop app.", color: t.Muted, center: true},
		}

	case profileViewEnterID:
		title = star + "  E N T E R   P R O F I L E   I D  " + star
		inputLabel = fmt.Sprintf("Profile ID (%d/%d) or SSH login", len(m.profile.input), profile.CodeSymbols)
		inputDisplay = strings.Repeat("*", len(m.profile.input))
		lines = []profileLine{
			{text: "Paste your 16-char Profile ID or ssh <id>@" + m.profileSSHHost(), color: t.Muted, center: true},
		}

	case profileViewMergeConfirm:
		target := "this profile"
		if m.profile.mergeNickname != "" {
			target = m.profile.mergeNickname
		}
		title = star + "  M E R G E   P R O G R E S S  " + star
		lines = []profileLine{
			{text: fmt.Sprintf("Add this session's progress to %s?", target), color: t.Text, bold: true, center: true},
			{text: fmt.Sprintf("%d win(s) %s %d image(s)", m.profile.mergeGuestWins, sep, m.profile.mergeGuestImages), color: t.Muted, center: true},
		}

	case profileViewSummary:
		snap := m.Profile.Snapshot()
		nick := profile.SanitizeNicknameForRender(snap.Nickname)
		if nick != "" {
			title = star + "  P R O F I L E  " + sep + "  " + nick + "  " + star
		} else {
			title = star + "  P R O F I L E  " + star
		}
		sum := profile.Summarize(m.Save, ProfileCatalog())
		for _, col := range sum.Collections {
			scoreStr := dash
			if col.Recorded > 0 {
				scoreStr = num(col.Score)
			}
			countStr := fmt.Sprintf("%2d/%-2d", col.Recorded, col.Total)
			row := fmt.Sprintf("%-24s %s %10s", col.Name, countStr, scoreStr)
			colColor := t.Text
			if col.Complete {
				colColor = t.Good
			}
			lines = append(lines, profileLine{text: row, color: colColor, center: true})
		}
		galRow := fmt.Sprintf("%-24s %d/%-13d", "Gallery", sum.GalleryEarned, sum.GalleryTotal)
		lines = append(lines, profileLine{text: galRow, color: t.Muted, center: true})
		visText := "Private"
		if snap.Public {
			visText = "Public"
		}
		statusLine := fmt.Sprintf("SSH: ssh %s@%s  %s  High scores: %s", dots, m.profileSSHHost(), sep, visText)
		lines = append(lines,
			profileLine{},
			profileLine{text: statusLine, color: t.Muted, center: true},
			profileLine{text: "Public High Scores: SSH Verified only.", color: t.Muted, center: true},
		)

	case profileViewNickname:
		title = star + "  N I C K N A M E  " + star
		inputLabel = "Nickname (1-8 chars: A-Z, 0-9, _ or -)"
		inputDisplay = m.profile.input
	}

	btns := m.profileButtons()
	btnRows := wrapProfileButtons(btns, inner)

	contentRows := 1 + 1 // title + blank
	if hasInput {
		contentRows += 3 // label + field + blank
	}
	contentRows += len(lines)
	if m.profile.errMsg != "" || m.profile.infoMsg != "" {
		contentRows += 2
	}
	contentRows += 1 + len(btnRows)
	if len(btnRows) > 1 {
		contentRows += len(btnRows) - 1
	}
	h := contentRows + 4
	if h > m.H-4 {
		h = m.H - 4
	}
	x := (m.W - w) / 2
	y := (m.H - h) / 2

	m.profileDrawBox(c, x, y, w, h, t)

	cy := y + 2
	c.putStyled(x+(w-cell.PlainWidth(title))/2, cy, title, t.Accent, t.Panel, true)
	cy += 2

	if hasInput {
		c.putStyled(x+(w-cell.PlainWidth(inputLabel))/2, cy, inputLabel, t.Muted, t.Panel, false)
		cy++
		fieldW := min(36, inner)
		fx := x + (w-fieldW)/2
		fieldBG := t.BG
		fieldFG := t.Text
		if m.profile.focus == 0 {
			fieldFG = t.Accent
		}
		shown := inputDisplay
		if m.profile.focus == 0 {
			shown += "_"
		}
		if len(shown) > fieldW-2 {
			shown = shown[len(shown)-(fieldW-2):]
		}
		c.putPadded(fx, cy, fieldW, " "+shown, fieldFG, fieldBG, m.profile.focus == 0)
		c.hit("profile:input", fx, cy, fieldW, 1)
		cy += 2
	}

	for _, ln := range lines {
		if ln.text != "" {
			text := ln.text
			if cell.PlainWidth(text) > inner {
				text = ansi.Truncate(text, inner, "")
			}
			lx := x + 3
			if ln.center {
				lx = x + max(2, (w-cell.PlainWidth(text))/2)
			}
			c.putStyled(lx, cy, text, ln.color, t.Panel, ln.bold)
		}
		cy++
	}

	if m.profile.errMsg != "" {
		cy++
		msg := m.profile.errMsg
		if cell.PlainWidth(msg) > inner {
			msg = ansi.Truncate(msg, inner, "")
		}
		c.putStyled(x+max(2, (w-cell.PlainWidth(msg))/2), cy, msg, t.Bad, t.Panel, true)
		cy++
	} else if m.profile.infoMsg != "" {
		cy++
		msg := m.profile.infoMsg
		if cell.PlainWidth(msg) > inner {
			msg = ansi.Truncate(msg, inner, "")
		}
		c.putStyled(x+max(2, (w-cell.PlainWidth(msg))/2), cy, msg, t.Good, t.Panel, false)
		cy++
	}

	btnBlockH := len(btnRows)
	if len(btnRows) > 1 {
		btnBlockH += len(btnRows) - 1
	}
	btnY := y + h - 2 - btnBlockH
	if btnY < cy+1 {
		btnY = cy + 1
	}
	activeBtn := m.profileButtonIndex()
	globalIdx := 0
	for rIdx, rowBtns := range btnRows {
		ry := btnY + rIdx*2
		if ry >= y+h-1 {
			break
		}
		startIdx := globalIdx
		centeredButtonRow(c, ry, rowBtns, func(i int) bool { return startIdx+i == activeBtn }, pt)
		globalIdx += len(rowBtns)
	}
}

func wrapProfileButtons(items []pauseItem, maxW int) [][]pauseItem {
	const gap = 3
	if len(items) == 0 {
		return nil
	}
	var rows [][]pauseItem
	var cur []pauseItem
	curW := 0
	for _, it := range items {
		bw := cell.PlainWidth(it.label) + 2
		add := bw
		if len(cur) > 0 {
			add += gap
		}
		if len(cur) > 0 && curW+add > maxW {
			rows = append(rows, cur)
			cur = []pauseItem{it}
			curW = bw
		} else {
			cur = append(cur, it)
			curW += add
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	return rows
}

func syntheticKeyPress(k string) tea.KeyPressMsg {
	switch k {
	case "esc":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape})
	case "enter":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter})
	case "space":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeySpace})
	case "tab":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyTab})
	case "shift+tab":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyTab, Mod: tea.ModShift})
	case "backspace":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyBackspace})
	case "up":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyUp})
	case "down":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyDown})
	case "left":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyLeft})
	case "right":
		return tea.KeyPressMsg(tea.Key{Code: tea.KeyRight})
	default:
		r := []rune(k)
		if len(r) == 1 {
			return tea.KeyPressMsg(tea.Key{Code: r[0], Text: k})
		}
		return tea.KeyPressMsg(tea.Key{Text: k})
	}
}
