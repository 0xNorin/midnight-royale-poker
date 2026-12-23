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
	"midnight-royale/internal/progress"
)

const (
	profileOpTimeout      = 2 * time.Second
	profileRevealQuietGap = 250 * time.Millisecond
)

type profileView uint8

const (
	profileViewGuest profileView = iota
	profileViewUnavailable
	profileViewCreateForm
	profileViewCodeReveal
	profileViewEnterCode
	profileViewMergeConfirm
	profileViewSummary
	profileViewNickname
	profileViewManage
	profileViewLocalCode
	profileViewRotateReveal
	profileViewDelete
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
	input            string // raw text input buffer (masked for codes, cleared on blur/close)
	errMsg           string
	infoMsg          string
	revealedCode     string // shown once on Create/Rotate; cleared immediately on dismiss/close
	revealBlocked    bool
	revealAt         time.Time

	mergeToken       string
	mergeNickname    string
	mergeGuestWins   int
	mergeGuestImages int

	rotateToken string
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

func (m *Model) profileHeaderLabel() string {
	if m.Profile == nil {
		return ""
	}
	sep := m.sym("·", "-")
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
	switch {
	case !m.Profile.Available():
		m.profile.view = profileViewUnavailable
	case m.Profile.Attached():
		m.profile.view = profileViewSummary
	default:
		m.profile.view = profileViewGuest
	}
	m.openModal("profile")
}

// closeProfile exits the Profile modal, clearing every temporary secret/input,
// cancelling any uncommitted reservation/rotation, and restoring the exact
// originating screen, selection, and focus unless keepSelection is true (after
// a successful restore/create that selected the profile's last milestone).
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
	ctx, cancel := context.WithTimeout(context.Background(), profileOpTimeout)
	defer cancel()
	if m.profile.mergeToken != "" {
		_ = m.Profile.CancelRestore(ctx, m.profile.mergeToken)
		m.profile.mergeToken = ""
	}
	if m.profile.rotateToken != "" {
		_ = m.Profile.CancelRotateCode(ctx, m.profile.rotateToken)
		m.profile.rotateToken = ""
	}
}

func (m *Model) clearProfileState() {
	m.profile = profileState{}
}

// clearProfileSensitiveInput wipes temporary form input on blur/disconnect so
// pasted codes never linger in memory.
func (m *Model) clearProfileSensitiveInput() {
	if m.Modal != "profile" {
		return
	}
	switch m.profile.view {
	case profileViewEnterCode, profileViewDelete, profileViewCreateForm, profileViewNickname:
		m.profile.input = ""
	}
}

func (m *Model) profileTextInputActive() bool {
	if m.Modal != "profile" {
		return false
	}
	switch m.profile.view {
	case profileViewCreateForm, profileViewEnterCode, profileViewNickname, profileViewDelete:
		return m.profile.focus == 0
	default:
		return false
	}
}

func (m *Model) profileMaskedInput() bool {
	return m.profile.view == profileViewEnterCode || m.profile.view == profileViewDelete
}

func (m *Model) profileButtons() []pauseItem {
	switch m.profile.view {
	case profileViewUnavailable:
		return []pauseItem{
			{"profile:back", "Back"},
		}
	case profileViewGuest:
		return []pauseItem{
			{"profile:create-start", "Create Save Code"},
			{"profile:enter-start", "Enter code"},
			{"profile:back", "Back"},
		}
	case profileViewCreateForm:
		return []pauseItem{
			{"profile:create-submit", "Create"},
			{"profile:create-skip", "Skip nickname"},
			{"profile:back-sub", "Back"},
		}
	case profileViewCodeReveal:
		return []pauseItem{
			{"profile:copy-code", "Copy to clipboard"},
			{"profile:code-saved", "I've saved it"},
		}
	case profileViewEnterCode:
		return []pauseItem{
			{"profile:enter-submit", "Restore"},
			{"profile:back-sub", "Back"},
		}
	case profileViewMergeConfirm:
		return []pauseItem{
			{"profile:merge-confirm", "Add and continue"},
			{"profile:merge-cancel", "Cancel"},
		}
	case profileViewSummary:
		return []pauseItem{
			{"profile:nickname-start", "Nickname"},
			{"profile:manage-start", "Manage"},
			{"profile:back", "Back"},
		}
	case profileViewNickname:
		return []pauseItem{
			{"profile:nickname-save", "Save"},
			{"profile:nickname-clear", "Clear"},
			{"profile:back-sub", "Back"},
		}
	case profileViewManage:
		snap := m.Profile.Snapshot()
		visLabel := "High scores: Private"
		if snap.Public {
			visLabel = "High scores: Public"
		}
		btns := []pauseItem{
			{"profile:toggle-visibility", visLabel},
		}
		if snap.CanRevealLocalCode {
			if m.Profile.LocalSaveCode() != "" {
				btns = append(btns, pauseItem{"profile:view-local-code", "View Save Code"})
			}
			btns = append(btns, pauseItem{"profile:enter-start", "Switch code"})
		}
		btns = append(btns,
			pauseItem{"profile:rotate-start", "Replace code"},
			pauseItem{"profile:delete-start", "Delete profile"},
			pauseItem{"profile:back-sub", "Back"},
		)
		return btns
	case profileViewLocalCode:
		return []pauseItem{
			{"profile:copy-code", "Copy to clipboard"},
			{"profile:back-sub", "Back"},
		}
	case profileViewRotateReveal:
		if m.profile.rotateToken == "rotated" {
			return []pauseItem{
				{"profile:copy-code", "Copy to clipboard"},
				{"profile:rotate-confirm", "I've saved it"},
			}
		}
		return []pauseItem{
			{"profile:copy-code", "Copy to clipboard"},
			{"profile:rotate-confirm", "Use new code"},
			{"profile:rotate-cancel", "Cancel"},
		}
	case profileViewDelete:
		return []pauseItem{
			{"profile:delete-confirm", "Delete permanently"},
			{"profile:back-sub", "Cancel"},
		}
	}
	return nil
}

func (m *Model) profileHasTextInput() bool {
	switch m.profile.view {
	case profileViewCreateForm, profileViewEnterCode, profileViewNickname, profileViewDelete:
		return true
	default:
		return false
	}
}

func (m *Model) profileFocusCount() int {
	n := len(m.profileButtons())
	if m.profileHasTextInput() {
		return n + 1 // focus 0 = input field, 1..n = buttons
	}
	return n
}

func (m *Model) profileButtonIndex() int {
	if m.profileHasTextInput() {
		return m.profile.focus - 1
	}
	return m.profile.focus
}

// profileKeyPress handles all keyboard input while m.Modal == "profile".
// It runs before global q, P, Help, Settings, and Dev shortcuts. Ctrl+C is
// handled earlier in Update and always quits deliberately.
func (m *Model) profileKeyPress(msg tea.KeyPressMsg) {
	if m.W < 100 || m.H < 35 {
		return
	}
	k := msg.String()
	key := msg.Key()
	repeat := key.IsRepeat

	// Protect newly revealed Save Codes from key-repeat or buffered Enter/Space.
	if m.profile.view == profileViewCodeReveal || m.profile.view == profileViewRotateReveal {
		if repeat {
			if m.profile.revealBlocked {
				m.profile.revealAt = m.now()
			}
			return
		}
	}

	if k == "esc" {
		m.profileHandleEsc()
		return
	}

	if m.profileTextInputActive() {
		switch k {
		case "tab", "down":
			m.profile.focus = (m.profile.focus + 1) % m.profileFocusCount()
			return
		case "shift+tab":
			count := m.profileFocusCount()
			m.profile.focus = (m.profile.focus + count - 1) % count
			return
		case "backspace":
			if len(m.profile.input) > 0 {
				m.profile.input = m.profile.input[:len(m.profile.input)-1]
				m.profile.errMsg = ""
			}
			return
		case "enter":
			m.profileSubmitPrimaryFromInput()
			return
		default:
			if key.Mod&(tea.ModCtrl|tea.ModAlt) != 0 {
				return
			}
			if key.Text != "" {
				m.profileAppendInput(key.Text)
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
		switch m.profile.view {
		case profileViewCodeReveal, profileViewLocalCode, profileViewRotateReveal:
			m.profile.revealBlocked = false
			m.profile.focus = 0
			m.profileActivate("profile:copy-code")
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
	// Focus the text field on paste so pasting directly after opening works seamlessly.
	m.profile.focus = 0
	m.profileAppendInput(content)
}

func (m *Model) profileAppendInput(s string) {
	m.profile.errMsg = ""
	if s == "" {
		return
	}
	// Reject multi-line paste as a whole without triggering submit.
	if strings.ContainsAny(s, "\r\n") {
		m.profile.errMsg = "Single-line input only."
		return
	}
	if m.profileMaskedInput() {
		// Save Code paste/type: bound raw paste to 64 bytes and validate ASCII.
		if len(s) > profile.MaxCodeInputBytes {
			m.profile.errMsg = "Input is too long for a Save Code."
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
				m.profile.errMsg = "Save Code uses A-Z and 0-9 (excluding I, L, O, U)."
				return
			}
		}
		// Append valid symbols up to 28.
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
				m.profile.errMsg = "Save Code is 28 characters."
				return
			}
			b.WriteByte(c)
		}
		m.profile.input = b.String()
		return
	}

	// Nickname input: reject invalid paste as a whole (non-ASCII, spaces,
	// controls, ANSI escapes, emoji, leading punctuation, or >8 chars).
	candidate := m.profile.input + s
	norm, err := profile.NormalizeNickname(candidate)
	if err != nil {
		m.profile.errMsg = "Use 1-8 ASCII characters: A-Z, 0-9, _ or - (starts with letter/digit)."
		return
	}
	m.profile.input = norm
}

func (m *Model) profileHandleEsc() {
	switch m.profile.view {
	case profileViewUnavailable, profileViewGuest, profileViewSummary:
		m.closeProfile(false)
	case profileViewCreateForm, profileViewEnterCode:
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		if m.profile.view == profileViewEnterCode && m.Profile != nil && m.Profile.Attached() {
			m.profile.view = profileViewManage
		} else {
			m.profile.view = profileViewGuest
		}
		m.profile.focus = 0
	case profileViewMergeConfirm:
		m.profileActivate("profile:merge-cancel")
	case profileViewCodeReveal:
		// Require deliberate "I've saved it" confirmation so Esc cannot
		// accidentally lose a newly generated Save Code.
		m.profile.infoMsg = "Save your code first, then choose I've saved it."
	case profileViewNickname, profileViewManage:
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewSummary
		m.profile.focus = 0
	case profileViewLocalCode:
		m.profile.revealedCode = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewManage
		m.profile.focus = 0
	case profileViewRotateReveal:
		if m.profile.rotateToken == "rotated" {
			m.profileActivate("profile:rotate-confirm")
		} else {
			m.profileActivate("profile:rotate-cancel")
		}
	case profileViewDelete:
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewManage
		m.profile.focus = 0
	}
}

func (m *Model) profileSubmitPrimaryFromInput() {
	switch m.profile.view {
	case profileViewCreateForm:
		m.profileActivate("profile:create-submit")
	case profileViewEnterCode:
		m.profileActivate("profile:enter-submit")
	case profileViewNickname:
		m.profileActivate("profile:nickname-save")
	case profileViewDelete:
		m.profileActivate("profile:delete-confirm")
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
	if id == "profile:copy-code" {
		m.profile.revealBlocked = false
		m.profile.focus = 0
	}
	if id == "profile:code-saved" || id == "profile:rotate-confirm" {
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

	case "profile:create-start":
		m.profile.view = profileViewCreateForm
		m.profile.focus = 0
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:create-skip":
		m.profile.input = ""
		m.profileRunCreate(ctx, "")

	case "profile:create-submit":
		m.profileRunCreate(ctx, m.profile.input)

	case "profile:copy-code":
		switch m.profile.view {
		case profileViewCodeReveal, profileViewLocalCode, profileViewRotateReveal:
			if m.profile.revealedCode == "" {
				return
			}
			m.pendingClipboard = m.profile.revealedCode
			m.profile.errMsg = ""
			m.profile.infoMsg = "Copied Save Code to clipboard."
		}

	case "profile:code-saved":
		// Wipe revealed Save Code from memory immediately and return to summary.
		m.profile.revealedCode = ""
		m.profile.revealBlocked = false
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewSummary
		m.profile.focus = 0

	case "profile:enter-start":
		m.profile.view = profileViewEnterCode
		m.profile.focus = 0
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:enter-submit":
		raw := m.profile.input
		m.profile.errMsg = ""
		ch, err := m.Profile.PrepareRestore(ctx, raw)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		// Wipe entered code immediately after verification.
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
		m.profile.view = profileViewGuest
		m.profile.focus = 0

	case "profile:nickname-start":
		m.profile.view = profileViewNickname
		m.profile.focus = 0
		m.profile.input = profile.SanitizeNicknameForRender(m.Profile.Snapshot().Nickname)
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:nickname-save":
		snap, err := m.Profile.Rename(ctx, m.profile.input)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.input = ""
		m.profile.errMsg = ""
		if snap.Nickname == "" {
			m.profile.infoMsg = "Nickname cleared."
		} else {
			m.profile.infoMsg = "Nickname updated."
		}
		m.profile.view = profileViewSummary
		m.profile.focus = 0

	case "profile:nickname-clear":
		if _, err := m.Profile.Rename(ctx, ""); err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = "Nickname cleared."
		m.profile.view = profileViewSummary
		m.profile.focus = 0

	case "profile:manage-start":
		m.profile.view = profileViewManage
		m.profile.focus = 0
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:toggle-visibility":
		wantPublic := !m.Profile.Snapshot().Public
		snap, err := m.Profile.SetVisibility(ctx, wantPublic)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.errMsg = ""
		if snap.Public {
			m.profile.infoMsg = "Public on High Scores (completed collections only)."
		} else {
			m.profile.infoMsg = "Profile set to Private."
		}

	case "profile:view-local-code":
		code := m.Profile.LocalSaveCode()
		if code == "" {
			m.profile.errMsg = "No local Save Code available on this device."
			return
		}
		m.profile.revealedCode = code
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewLocalCode
		m.profile.focus = 0

	case "profile:rotate-start":
		ch, err := m.Profile.BeginRotateCode(ctx)
		if err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.rotateToken = ch.Token
		m.profile.revealedCode = ch.NewSaveCode
		m.profile.revealBlocked = true
		m.profile.revealAt = m.now()
		m.profile.errMsg = ""
		m.profile.infoMsg = ""
		m.profile.view = profileViewRotateReveal
		m.profile.focus = 0

	case "profile:rotate-confirm":
		tok := m.profile.rotateToken
		if err := m.Profile.ConfirmRotateCode(ctx, tok); err != nil {
			m.profile.errMsg = profileUserError(err) + " Previous code still works."
			return
		}
		m.profile.rotateToken = ""
		m.profile.revealedCode = ""
		m.profile.revealBlocked = false
		m.profile.errMsg = ""
		if tok == "rotated" {
			m.profile.infoMsg = "New Save Code saved on this device."
		} else {
			m.profile.infoMsg = "New Save Code active. Previous code disabled."
		}
		m.profile.view = profileViewManage
		m.profile.focus = 0

	case "profile:rotate-cancel":
		tok := m.profile.rotateToken
		m.profile.rotateToken = ""
		m.profile.revealedCode = ""
		m.profile.revealBlocked = false
		_ = m.Profile.CancelRotateCode(ctx, tok)
		m.profile.errMsg = ""
		m.profile.infoMsg = "Cancelled. Previous Save Code still works."
		m.profile.view = profileViewManage
		m.profile.focus = 0

	case "profile:delete-start":
		m.profile.view = profileViewDelete
		m.profile.focus = 0
		m.profile.input = ""
		m.profile.errMsg = ""
		m.profile.infoMsg = ""

	case "profile:delete-confirm":
		raw := m.profile.input
		if err := m.Profile.Delete(ctx, raw); err != nil {
			m.profile.errMsg = profileUserError(err)
			return
		}
		m.profile.input = ""
		// Wipe session progress and return to a fresh guest.
		m.Save = progress.NewData()
		m.syncCompletedMarkers()
		m.persistProgress()
		m.GalleryDetail = false
		m.GalleryScroll = 0
		m.GalleryCursor = 0
		m.guestVictoryHintPending = false
		m.guestVictoryHintShown = false
		m.profileBanner = "Profile deleted. Playing as Guest."
		m.closeProfile(false)
	}
}

func (m *Model) profileRunCreate(ctx context.Context, rawNick string) {
	m.profile.errMsg = ""
	res, err := m.Profile.Create(ctx, rawNick)
	if err != nil {
		m.profile.errMsg = profileUserError(err)
		return
	}
	m.profile.input = ""
	m.ApplyProfileSnapshot(res.Snapshot)
	m.persistProgress()
	m.profile.selectionUpdated = true
	m.profile.revealedCode = res.SaveCode
	m.profile.revealBlocked = true
	m.profile.revealAt = m.now()
	m.profile.infoMsg = ""
	m.profile.view = profileViewCodeReveal
	m.profile.focus = 0
}

func restoredBanner(nick string) string {
	clean := profile.SanitizeNicknameForRender(nick)
	if clean != "" {
		return "Welcome back, " + clean
	}
	return "Progress restored"
}

func profileUserError(err error) string {
	switch {
	case errors.Is(err, profile.ErrInvalidCode):
		return "Enter all 28 characters (A-Z, 0-9, no I/L/O/U)."
	case errors.Is(err, profile.ErrInvalidNickname):
		return "Use 1-8 ASCII characters: A-Z, 0-9, _ or - (starts with letter/digit)."
	case errors.Is(err, profile.ErrCodeNotRecognized):
		return "Code not recognized or expired."
	case errors.Is(err, profile.ErrProfileInUse):
		return "Profile already open. Close the other game and retry."
	case errors.Is(err, profile.ErrRateLimited):
		return "Too many attempts. Wait a moment and try again."
	case errors.Is(err, profile.ErrSchemaUnsupported):
		return "Profile storage version is not supported."
	case errors.Is(err, profile.ErrStorageUnavailable):
		return "Profile storage unavailable. Try again shortly."
	default:
		return "Could not complete request. Try again."
	}
}

func (m *Model) profileDrawBox(c *Canvas, x, y, w, h int, t Theme) {
	c.fill(x+1, y+1, w-2, h-2, t.Panel)
	tl, tr, bl, br := m.sym("╭", "+"), m.sym("╮", "+"), m.sym("╰", "+"), m.sym("╯", "+")
	hz := '─'
	vt := "│"
	if m.Config.ASCII {
		hz = '-'
		vt = "|"
	}
	c.putStyled(x, y, tl, t.Accent, "", false)
	c.putRepeat(x+1, y, hz, max(0, w-2), t.Accent, "", false)
	c.putStyled(x+w-1, y, tr, t.Accent, "", false)
	c.putStyled(x, y+h-1, bl, t.Accent, "", false)
	c.putRepeat(x+1, y+h-1, hz, max(0, w-2), t.Accent, "", false)
	c.putStyled(x+w-1, y+h-1, br, t.Accent, "", false)
	for i := 1; i < h-1; i++ {
		c.putStyled(x, y+i, vt, t.Accent, "", false)
		c.putStyled(x+w-1, y+i, vt, t.Accent, "", false)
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

	sep := m.sym("·", "-")
	dash := m.sym("—", "-")

	switch m.profile.view {
	case profileViewUnavailable:
		title = "PROFILE"
		lines = []profileLine{
			{text: "Saves unavailable " + sep + " Guest only", color: t.Bad, bold: true, center: true},
			{text: "Progress lasts until you disconnect.", color: t.Muted, center: true},
		}

	case profileViewGuest:
		title = "PROFILE   /   GUEST"
		lines = []profileLine{
			{text: "Progress lasts until you disconnect.", color: t.Text, center: true},
			{text: "Save your gallery and scores with a private code.", color: t.Muted, center: true},
		}
		stats := m.Profile.GuestStats()
		if stats.HasRewards {
			summary := fmt.Sprintf("This session: %d win(s) %s %d image(s) unsaved", stats.Wins, sep, stats.Images)
			color := t.Muted
			if stats.AtCap {
				summary = "Session reward limit reached — save your progress now."
				color = t.Bad
			} else if stats.NearCap {
				summary = fmt.Sprintf("Approaching guest limit (%d/%d wins) — save soon.", stats.Wins, stats.MaxWins)
				color = t.Accent
			}
			lines = append(lines, profileLine{}, profileLine{text: summary, color: color, center: true})
		}

	case profileViewCreateForm:
		title = "CREATE SAVE CODE"
		inputLabel = "Nickname (optional, up to 8 characters)"
		inputDisplay = m.profile.input
		lines = []profileLine{
			{text: fmt.Sprintf("Keep your save active by returning within %d days.", m.Profile.RetentionDays()), color: t.Muted, center: true},
			{text: "Your private code will be shown once after creation.", color: t.Muted, center: true},
		}

	case profileViewCodeReveal:
		title = "YOUR SAVE CODE"
		lines = []profileLine{
			{text: m.profile.revealedCode, color: t.Accent, bold: true, center: true},
			{},
			{text: "Keep this code private. Anyone with it can play as you.", color: t.Text, center: true},
			{text: "Enter it next time to restore your gallery and scores.", color: t.Muted, center: true},
		}

	case profileViewEnterCode:
		title = "ENTER SAVE CODE"
		inputLabel = fmt.Sprintf("Save Code (%d/28) — paste or type", len(m.profile.input))
		inputDisplay = maskSaveCode(m.profile.input)
		lines = []profileLine{
			{text: "Input is masked. Press Enter to restore or Esc to go back.", color: t.Muted, center: true},
		}

	case profileViewMergeConfirm:
		target := "this profile"
		if m.profile.mergeNickname != "" {
			target = m.profile.mergeNickname
		}
		title = "MERGE SESSION PROGRESS"
		lines = []profileLine{
			{text: fmt.Sprintf("Add this session's progress to %s?", target), color: t.Text, bold: true, center: true},
			{text: fmt.Sprintf("%d win(s) %s %d image(s) from this session", m.profile.mergeGuestWins, sep, m.profile.mergeGuestImages), color: t.Muted, center: true},
		}

	case profileViewSummary:
		snap := m.Profile.Snapshot()
		nick := profile.SanitizeNicknameForRender(snap.Nickname)
		if nick != "" {
			title = "PROFILE   /   " + nick
		} else {
			title = "PROFILE   /   SAVED"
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

	case profileViewNickname:
		title = "NICKNAME"
		inputLabel = "Arcade nickname (1-8 chars: A-Z, 0-9, _ or -)"
		inputDisplay = m.profile.input
		lines = []profileLine{
			{text: "Optional and non-unique. Clear stores no nickname.", color: t.Muted, center: true},
		}

	case profileViewManage:
		title = "MANAGE PROFILE"
		snap := m.Profile.Snapshot()
		visNote := "Leaderboard: Private (scores stay personal)."
		if snap.Public {
			visNote = "Leaderboard: Public (completed collections appear on High Scores)."
		}
		lines = []profileLine{
			{text: visNote, color: t.Text, center: true},
			{text: fmt.Sprintf("Profiles expire after %d days of inactivity.", m.Profile.RetentionDays()), color: t.Muted, center: true},
		}
		if !snap.CanRevealLocalCode {
			lines = append(lines, profileLine{text: "Disconnecting signs out automatically.", color: t.Muted, center: true})
		}

	case profileViewLocalCode:
		title = "YOUR SAVE CODE"
		lines = []profileLine{
			{text: m.profile.revealedCode, color: t.Accent, bold: true, center: true},
			{},
			{text: "Saved locally on this device for automatic sync.", color: t.Text, center: true},
			{text: "Keep it private. Enter it on SSH or a new PC to restore.", color: t.Muted, center: true},
		}

	case profileViewRotateReveal:
		title = "NEW SAVE CODE"
		if m.profile.rotateToken == "rotated" {
			lines = []profileLine{
				{text: m.profile.revealedCode, color: t.Accent, bold: true, center: true},
				{},
				{text: "Saved locally on this device. Previous code is now disabled.", color: t.Text, center: true},
				{text: "Keep a private copy for SSH or reinstalling this PC.", color: t.Muted, center: true},
			}
		} else {
			lines = []profileLine{
				{text: m.profile.revealedCode, color: t.Accent, bold: true, center: true},
				{},
				{text: "Your previous code stays active until you confirm.", color: t.Text, center: true},
				{text: "Save this new code privately before choosing Use new code.", color: t.Muted, center: true},
			}
		}

	case profileViewDelete:
		title = "DELETE PROFILE"
		inputLabel = fmt.Sprintf("Re-enter current Save Code (%d/28)", len(m.profile.input))
		inputDisplay = maskSaveCode(m.profile.input)
		lines = []profileLine{
			{text: "Permanently deletes this profile, gallery and scores.", color: t.Bad, bold: true, center: true},
			{text: "This cannot be undone.", color: t.Muted, center: true},
		}
	}

	btns := m.profileButtons()
	btnRows := wrapProfileButtons(btns, inner)

	// Calculate total panel height cleanly.
	contentRows := 1 + 1 // title + blank
	if hasInput {
		contentRows += 3 // label + field + blank
	}
	contentRows += len(lines)
	if m.profile.errMsg != "" {
		contentRows += 2
	} else if m.profile.infoMsg != "" {
		contentRows += 2
	}
	contentRows += 1 + len(btnRows) // blank + button rows
	if len(btnRows) > 1 {
		contentRows += len(btnRows) - 1 // 1-row vertical gap between wrapped button rows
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
		fieldW := min(40, inner)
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

func maskSaveCode(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if i > 0 && i%profile.CodeGroupSize == 0 {
			b.WriteByte('-')
		}
		b.WriteByte('*')
	}
	return b.String()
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
