package ui

import (
	"os"

	tea "charm.land/bubbletea/v2"
)

// writeNativeClipboard writes text to the local OS clipboard on non-hosted
// desktop sessions (where terminals such as macOS Terminal.app or Windows
// conhost may not support OSC 52). Overridden in tests so unit tests never
// touch the host clipboard.
var writeNativeClipboard = platformWriteNativeClipboard

// isRemoteSSHSession reports whether the desktop binary itself is running
// inside an external SSH session (where OSC 52 targets the remote user's
// clipboard and local OS clipboard helpers would target the wrong host).
var isRemoteSSHSession = func() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != ""
}

func (m *Model) clipboardCommands(clip string) []tea.Cmd {
	if clip == "" {
		return nil
	}
	cmds := []tea.Cmd{tea.SetClipboard(clip)}
	if !m.Config.Hosted && !isRemoteSSHSession() {
		if fn := writeNativeClipboard; fn != nil {
			cmds = append(cmds, func() tea.Msg {
				_ = fn(clip)
				return nil
			})
		}
	}
	return cmds
}
