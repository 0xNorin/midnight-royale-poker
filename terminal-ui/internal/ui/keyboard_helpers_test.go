package ui

// Keyboard input helpers shared by both builds: they drive the real Update
// dispatch (key, paste and clipboard messages), not the screen helpers.

import (
	tea "charm.land/bubbletea/v2"
)

func keyCmd(m *Model, k tea.Key) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg(k))
	return cmd
}

func pressNamed(m *Model, code rune) tea.Cmd { return keyCmd(m, tea.Key{Code: code}) }

func pressRune(m *Model, r rune) tea.Cmd { return keyCmd(m, tea.Key{Code: r, Text: string(r)}) }
