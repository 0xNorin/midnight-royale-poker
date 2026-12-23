//go:build darwin

package ui

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const nativeClipboardTimeout = 2 * time.Second

// platformWriteNativeClipboard writes text to the macOS pasteboard via pbcopy
// over stdin (never argv), ensuring copying works in Apple Terminal.app as well
// as OSC 52 terminals.
func platformWriteNativeClipboard(content string) error {
	path, err := exec.LookPath("pbcopy")
	if err != nil {
		path = "/usr/bin/pbcopy"
	}
	ctx, cancel := context.WithTimeout(context.Background(), nativeClipboardTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Stdin = strings.NewReader(content)
	cmd.Stdout = nil
	cmd.Stderr = nil
	return cmd.Run()
}
