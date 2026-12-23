//go:build !windows && !darwin

package ui

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

const nativeClipboardTimeout = 2 * time.Second

// platformWriteNativeClipboard writes text to the local Linux/Unix clipboard
// via stdin (never argv). On failure or headless terminals, OSC 52 remains the
// primary transport.
func platformWriteNativeClipboard(content string) error {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if err := runClipboardCommand(content, "wl-copy"); err == nil {
			return nil
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if err := runClipboardCommand(content, "xclip", "-selection", "clipboard"); err == nil {
			return nil
		}
		if err := runClipboardCommand(content, "xsel", "--clipboard", "--input"); err == nil {
			return nil
		}
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" || os.Getenv("WSL_INTEROP") != "" {
		if err := runClipboardCommand(content, "clip.exe"); err == nil {
			return nil
		}
		if err := runClipboardCommand(content, "/mnt/c/Windows/System32/clip.exe"); err == nil {
			return nil
		}
	}
	return errors.New("native clipboard unavailable")
}

func runClipboardCommand(content, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), nativeClipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(content)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}
