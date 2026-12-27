//go:build !windows

package main

import (
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"

	"midnight-royale/internal/directterm"
	"midnight-royale/internal/ui"
)

func runDesktopDirect(m *ui.Model, termProfile colorprofile.Profile, onReady func(send func(tea.Msg))) error {
	fd := os.Stdin.Fd()
	if !term.IsTerminal(fd) {
		// Fall back cleanly to legacy Bubble Tea when stdin is not a TTY.
		prog := tea.NewProgram(m, tea.WithColorProfile(termProfile), tea.WithFilter(ui.FilterUnchangedHover))
		if onReady != nil {
			onReady(prog.Send)
		}
		_, err := prog.Run()
		return err
	}

	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() { _ = term.Restore(fd, oldState) }()

	w, h, err := term.GetSize(os.Stdout.Fd())
	if err != nil || w <= 0 || h <= 0 {
		w, h = 104, 40
	}

	winCh := make(chan tea.WindowSizeMsg, 8)
	sigWinch := make(chan os.Signal, 4)
	signal.Notify(sigWinch, syscall.SIGWINCH)
	defer signal.Stop(sigWinch)
	go func() {
		for range sigWinch {
			if nw, nh, err := term.GetSize(os.Stdout.Fd()); err == nil && nw > 0 && nh > 0 {
				msg := tea.WindowSizeMsg{Width: nw, Height: nh}
				// Drop stale queued resize so the final terminal size is never lost.
				for {
					select {
					case winCh <- msg:
						goto sent
					default:
						select {
						case <-winCh:
						default:
						}
					}
				}
			sent:
			}
		}
	}()

	prog := directterm.NewProgram(
		m,
		directterm.WithInput(os.Stdin),
		directterm.WithOutput(os.Stdout),
		directterm.WithWindowSize(w, h),
		directterm.WithWindowSizeCh(winCh),
		directterm.WithColorProfile(termProfile),
		directterm.WithFilter(ui.FilterUnchangedHover),
	)
	if onReady != nil {
		onReady(prog.Send)
	}
	_, err = prog.Run()
	return err
}
