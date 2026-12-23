//go:build windows

package ui

import (
	"errors"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	clipboardUnicodeText  = 13
	clipboardGMEMMoveable = 0x0002
)

var (
	clipboardUser32       = windows.NewLazySystemDLL("user32.dll")
	clipboardKernel32     = windows.NewLazySystemDLL("kernel32.dll")
	clipboardOpen         = clipboardUser32.NewProc("OpenClipboard")
	clipboardClose        = clipboardUser32.NewProc("CloseClipboard")
	clipboardEmpty        = clipboardUser32.NewProc("EmptyClipboard")
	clipboardSetData      = clipboardUser32.NewProc("SetClipboardData")
	clipboardGlobalAlloc  = clipboardKernel32.NewProc("GlobalAlloc")
	clipboardGlobalFree   = clipboardKernel32.NewProc("GlobalFree")
	clipboardGlobalLock   = clipboardKernel32.NewProc("GlobalLock")
	clipboardGlobalUnlock = clipboardKernel32.NewProc("GlobalUnlock")
	clipboardMoveMemory   = clipboardKernel32.NewProc("RtlMoveMemory")
)

// platformWriteNativeClipboard writes UTF-16 text to the Windows clipboard via
// the native Win32 API (CF_UNICODETEXT). This works in Windows Terminal,
// ConPTY, and legacy conhost.exe without spawning a subprocess or placing
// secrets on a command line.
func platformWriteNativeClipboard(content string) error {
	opened := false
	for attempt := 0; attempt < 6; attempt++ {
		ok, _, _ := clipboardOpen.Call(0)
		if ok != 0 {
			opened = true
			break
		}
		if attempt < 5 {
			time.Sleep(15 * time.Millisecond)
		}
	}
	if !opened {
		return errors.New("open Windows clipboard")
	}
	defer clipboardClose.Call()

	if empty, _, _ := clipboardEmpty.Call(); empty == 0 {
		return errors.New("empty Windows clipboard")
	}

	units := append(utf16.Encode([]rune(content)), 0)
	byteLen := uintptr(len(units) * 2)
	handle, _, _ := clipboardGlobalAlloc.Call(clipboardGMEMMoveable, byteLen)
	if handle == 0 {
		return errors.New("allocate Windows clipboard memory")
	}
	ptr, _, _ := clipboardGlobalLock.Call(handle)
	if ptr == 0 {
		clipboardGlobalFree.Call(handle)
		return errors.New("lock Windows clipboard memory")
	}
	clipboardMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&units[0])), byteLen)
	clipboardGlobalUnlock.Call(handle)

	if set, _, _ := clipboardSetData.Call(clipboardUnicodeText, handle); set == 0 {
		// SetClipboardData failed, so the system does not own the handle.
		clipboardGlobalFree.Call(handle)
		return errors.New("set Windows clipboard data")
	}
	return nil
}
