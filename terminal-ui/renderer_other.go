//go:build windows

package main

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"midnight-royale/internal/ui"
)

func runDesktopDirect(m *ui.Model, termProfile colorprofile.Profile, onReady func(send func(tea.Msg))) error {
	// Windows console uses Bubble Tea's native Win32 console input driver while
	// sharing the exact same *ui.Model, Amiga UI, 180 living scenes, and audio.
	prog := tea.NewProgram(m, tea.WithColorProfile(termProfile), tea.WithFilter(ui.FilterUnchangedHover))
	if onReady != nil {
		onReady(prog.Send)
	}
	_, err := prog.Run()
	return err
}
