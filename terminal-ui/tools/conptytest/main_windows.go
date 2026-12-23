//go:build windows

// Standalone Windows ConPTY test host for Midnight Royale.
//
// Starts the real Windows midnight-royale.exe inside a native Windows
// PseudoConsole (CreatePseudoConsole / ResizePseudoConsole / ClosePseudoConsole)
// with separate I/O pipes, parallel reader/writer goroutines, a Job Object
// (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE) so child processes can never leak,
// isolated temporary profile environment, SGR mouse and keyboard injection,
// dynamic resizes, and raw VT capture for independent verification.
//
// This tool lives in its own main package under tools/conptytest and is never
// imported or bundled into the shipped game binary.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procUpdateProcThreadAttr = kernel32.NewProc("UpdateProcThreadAttribute")
)

type stepEvent struct {
	AtMS   int64  `json:"at_ms"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Offset int    `json:"raw_offset"`
}

type runReport struct {
	Binary      string      `json:"binary"`
	Seed        int64       `json:"seed"`
	ExitCode    uint32      `json:"exit_code"`
	BytesRead   int         `json:"bytes_read"`
	AltExitSeen bool        `json:"alt_exit_seen"`
	MouseOnSeen bool        `json:"mouse_on_seen"`
	RGBSeen     bool        `json:"rgb_seen"`
	Events      []stepEvent `json:"events"`
	Error       string      `json:"error,omitempty"`
}

// vtTracker captures raw bytes (up to 8 MiB) AND maintains a minimal plain-text
// virtual terminal grid so waitForScreen works accurately even when ultraviolet
// or ConPTY emits minimal 4-byte character diffs instead of full-line repaints.
type vtTracker struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	w, h    int
	grid    []rune
	x, y    int
	pending []byte
}

func newVTTracker(w, h int) *vtTracker {
	t := &vtTracker{w: w, h: h}
	t.resetGrid(w, h)
	return t
}

func (t *vtTracker) resetGrid(w, h int) {
	t.w, t.h = w, h
	t.grid = make([]rune, w*h)
	for i := range t.grid {
		t.grid[i] = ' '
	}
	t.x, t.y = 0, 0
}

func (t *vtTracker) Resize(w, h int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.resetGrid(w, h)
}

func (t *vtTracker) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	const limit = 8 << 20
	if rem := limit - t.buf.Len(); rem > 0 {
		if len(p) > rem {
			t.buf.Write(p[:rem])
		} else {
			t.buf.Write(p)
		}
	}
	t.pending = append(t.pending, p...)
	for len(t.pending) > 0 {
		n := t.step(t.pending)
		if n == 0 {
			break
		}
		t.pending = t.pending[n:]
	}
	return len(p), nil
}

func (t *vtTracker) clearRange(from, to int) {
	from = max(0, from)
	to = min(len(t.grid), to)
	for i := from; i < to; i++ {
		t.grid[i] = ' '
	}
}

func (t *vtTracker) step(p []byte) int {
	switch b := p[0]; {
	case b == '\r':
		t.x = 0
		return 1
	case b == '\n':
		if t.y < t.h-1 {
			t.y++
		}
		return 1
	case b == '\b':
		if t.x > 0 {
			t.x--
		}
		return 1
	case b == '\t':
		t.x = min(t.w-1, (t.x/8+1)*8)
		return 1
	case b == 0x1b:
		return t.escape(p)
	case b < 0x20:
		return 1
	default:
		if !utf8.FullRune(p) {
			return 0
		}
		r, n := utf8.DecodeRune(p)
		if t.x >= t.w {
			t.x = 0
			if t.y < t.h-1 {
				t.y++
			}
		}
		if t.y >= 0 && t.y < t.h && t.x >= 0 && t.x < t.w {
			t.grid[t.y*t.w+t.x] = r
		}
		t.x++
		return n
	}
}

func (t *vtTracker) escape(p []byte) int {
	if len(p) < 2 {
		return 0
	}
	switch p[1] {
	case ']', 'P':
		for i := 2; i < len(p); i++ {
			if p[i] == 0x07 {
				return i + 1
			}
			if p[i] == 0x1b && i+1 < len(p) && p[i+1] == '\\' {
				return i + 2
			}
		}
		if len(p) > 4096 {
			return len(p)
		}
		return 0
	case '[':
	default:
		return 2
	}
	end := 2
	for end < len(p) && (p[end] < 0x40 || p[end] > 0x7e) {
		end++
	}
	if end == len(p) {
		return 0
	}
	params := string(p[2:end])
	final := p[end]
	param := func(idx, def int) int {
		if strings.HasPrefix(params, "?") || strings.HasPrefix(params, ">") {
			return def
		}
		parts := strings.Split(params, ";")
		if idx < len(parts) && parts[idx] != "" {
			if v, err := strconv.Atoi(parts[idx]); err == nil && v > 0 {
				return v
			}
		}
		return def
	}
	switch final {
	case 'H', 'f':
		t.y = min(t.h-1, max(0, param(0, 1)-1))
		t.x = min(t.w-1, max(0, param(1, 1)-1))
	case 'A':
		t.y = max(0, t.y-param(0, 1))
	case 'B':
		t.y = min(t.h-1, t.y+param(0, 1))
	case 'C':
		t.x = min(t.w-1, t.x+param(0, 1))
	case 'D':
		t.x = max(0, t.x-param(0, 1))
	case 'G', '`':
		t.x = min(t.w-1, max(0, param(0, 1)-1))
	case 'd':
		t.y = min(t.h-1, max(0, param(0, 1)-1))
	case 'J':
		mode := 0
		if params != "" {
			mode, _ = strconv.Atoi(params)
		}
		if mode == 2 || mode == 3 {
			t.clearRange(0, len(t.grid))
		} else if mode == 0 {
			t.clearRange(t.y*t.w+min(t.x, t.w-1), len(t.grid))
		}
	case 'K':
		mode := 0
		if params != "" {
			mode, _ = strconv.Atoi(params)
		}
		if mode == 0 {
			t.clearRange(t.y*t.w+min(t.x, t.w-1), (t.y+1)*t.w)
		} else if mode == 2 {
			t.clearRange(t.y*t.w, (t.y+1)*t.w)
		}
	case 'X':
		n := param(0, 1)
		t.clearRange(t.y*t.w+min(t.x, t.w-1), min((t.y+1)*t.w, t.y*t.w+min(t.x, t.w-1)+n))
	}
	return end + 1
}

func (t *vtTracker) len() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.buf.Len()
}

func (t *vtTracker) text() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var b strings.Builder
	b.Grow((t.w + 1) * t.h)
	for y := range t.h {
		b.WriteString(string(t.grid[y*t.w : (y+1)*t.w]))
		b.WriteByte('\n')
	}
	return b.String()
}

func (t *vtTracker) bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return bytes.Clone(t.buf.Bytes())
}

func main() {
	bin := flag.String("bin", "", "path to midnight-royale.exe")
	outDir := flag.String("out", "", "directory for raw.vt and report.json")
	seed := flag.Int64("seed", 13, "deterministic game seed")
	colors := flag.String("colors", "truecolor", "color palette: truecolor, 256, 16")
	asciiFlag := flag.Bool("ascii", false, "pass --ascii")
	timeout := flag.Duration("timeout", 35*time.Second, "overall execution timeout")
	flag.Parse()

	if *bin == "" || *outDir == "" {
		fmt.Fprintln(os.Stderr, "usage: conptytest -bin <exe> -out <dir> [-seed 13] [-colors truecolor]")
		os.Exit(2)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir out:", err)
		os.Exit(1)
	}

	report, raw, err := runConPTY(*bin, *seed, *colors, *asciiFlag, *timeout)
	if err != nil {
		report.Error = err.Error()
	}
	_ = os.WriteFile(filepath.Join(*outDir, "raw.vt"), raw, 0o644)
	if data, merr := json.MarshalIndent(report, "", "  "); merr == nil {
		_ = os.WriteFile(filepath.Join(*outDir, "report.json"), data, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "conptytest FAIL:", err)
		os.Exit(1)
	}
	fmt.Printf("conptytest OK: exit=%d bytes=%d events=%d rgb=%v mouse=%v altExit=%v\n",
		report.ExitCode, report.BytesRead, len(report.Events), report.RGBSeen, report.MouseOnSeen, report.AltExitSeen)
}

func runConPTY(exe string, seed int64, colors string, asciiFlag bool, timeout time.Duration) (runReport, []byte, error) {
	started := time.Now()
	rep := runReport{Binary: exe, Seed: seed}
	tracker := newVTTracker(104, 40)

	profileDir, err := os.MkdirTemp("", "mr-conpty-profile-*")
	if err != nil {
		return rep, nil, fmt.Errorf("temp profile: %w", err)
	}
	defer os.RemoveAll(profileDir)

	var ptyInRead, hostInWrite windows.Handle
	var hostOutRead, ptyOutWrite windows.Handle
	if err := windows.CreatePipe(&ptyInRead, &hostInWrite, nil, 0); err != nil {
		return rep, nil, fmt.Errorf("create input pipe: %w", err)
	}
	defer safeClose(&hostInWrite)

	if err := windows.CreatePipe(&hostOutRead, &ptyOutWrite, nil, 0); err != nil {
		safeClose(&ptyInRead)
		return rep, nil, fmt.Errorf("create output pipe: %w", err)
	}
	defer safeClose(&hostOutRead)

	var hPC windows.Handle
	if err := windows.CreatePseudoConsole(windows.Coord{X: 104, Y: 40}, ptyInRead, ptyOutWrite, 0, &hPC); err != nil {
		safeClose(&ptyInRead)
		safeClose(&ptyOutWrite)
		return rep, nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}
	safeClose(&ptyInRead)
	safeClose(&ptyOutWrite)

	var ptyClosed sync.Once
	closePTY := func() {
		ptyClosed.Do(func() {
			windows.ClosePseudoConsole(hPC)
		})
	}
	defer closePTY()

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return rep, nil, fmt.Errorf("CreateJobObject: %w", err)
	}
	defer windows.CloseHandle(job)
	var jobInfo windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	jobInfo.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&jobInfo)),
		uint32(unsafe.Sizeof(jobInfo)),
	); err != nil {
		return rep, nil, fmt.Errorf("SetInformationJobObject: %w", err)
	}

	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return rep, nil, fmt.Errorf("NewProcThreadAttributeList: %w", err)
	}
	defer attrList.Delete()
	r1, _, callErr := procUpdateProcThreadAttr.Call(
		uintptr(unsafe.Pointer(attrList.List())),
		0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		uintptr(hPC),
		unsafe.Sizeof(hPC),
		0,
		0,
	)
	if r1 == 0 {
		return rep, nil, fmt.Errorf("UpdateProcThreadAttribute: %w", callErr)
	}

	readDone := make(chan struct{})
	var writeMu sync.Mutex
	sendBytes := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		var written uint32
		return windows.WriteFile(hostInWrite, data, &written, nil)
	}

	go func() {
		defer close(readDone)
		buf := make([]byte, 32768)
		for {
			var n uint32
			rerr := windows.ReadFile(hostOutRead, buf, &n, nil)
			if n > 0 {
				chunk := buf[:n]
				_, _ = tracker.Write(chunk)
				if bytes.Contains(chunk, []byte("\x1b[6n")) {
					_ = sendBytes([]byte("\x1b[1;1R"))
				}
			}
			if rerr != nil {
				if errors.Is(rerr, windows.ERROR_BROKEN_PIPE) || errors.Is(rerr, io.EOF) {
					return
				}
				return
			}
		}
	}()

	args := []string{
		exe,
		fmt.Sprintf("--demo-seed=%d", seed),
		"--reduced-motion",
		"--no-save",
		"--colors=" + colors,
	}
	if asciiFlag {
		args = append(args, "--ascii")
	}
	cmdLine := windows.ComposeCommandLine(args)
	cmdPtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		return rep, nil, err
	}
	cwdPtr, err := windows.UTF16PtrFromString(profileDir)
	if err != nil {
		return rep, nil, err
	}
	envBlock := buildEnvBlock(profileDir)

	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrList.List()
	si.Flags = windows.STARTF_USESTDHANDLES

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if err := windows.CreateProcess(
		nil,
		cmdPtr,
		nil,
		nil,
		false,
		flags,
		&envBlock[0],
		cwdPtr,
		&si.StartupInfo,
		&pi,
	); err != nil {
		return rep, tracker.bytes(), fmt.Errorf("CreateProcess: %w", err)
	}
	defer windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)

	if err := windows.AssignProcessToJobObject(job, pi.Process); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		return rep, tracker.bytes(), fmt.Errorf("AssignProcessToJobObject: %w", err)
	}
	if _, err := windows.ResumeThread(pi.Thread); err != nil {
		_ = windows.TerminateProcess(pi.Process, 1)
		return rep, tracker.bytes(), fmt.Errorf("ResumeThread: %w", err)
	}

	overallDeadline := started.Add(timeout)

	record := func(kind, detail string, w, h int) {
		rep.Events = append(rep.Events, stepEvent{
			AtMS:   time.Since(started).Milliseconds(),
			Kind:   kind,
			Detail: detail,
			Width:  w,
			Height: h,
			Offset: tracker.len(),
		})
	}

	waitForScreen := func(needle, absent string, limit time.Duration) error {
		deadline := time.Now().Add(limit)
		if deadline.After(overallDeadline) {
			deadline = overallDeadline
		}
		lastLen, quiet := -1, 0
		for time.Now().Before(deadline) {
			scr := tracker.text()
			if strings.Contains(scr, "panic:") || strings.Contains(scr, "fatal error:") {
				return fmt.Errorf("child panicked while waiting for %q", needle)
			}
			curLen := tracker.len()
			hasNeedle := needle == "" || strings.Contains(scr, needle)
			hasAbsent := absent != "" && strings.Contains(scr, absent)
			if hasNeedle && !hasAbsent {
				if curLen == lastLen {
					quiet++
					if quiet >= 3 {
						return nil
					}
				} else {
					quiet = 0
					lastLen = curLen
				}
			}
			if st, _ := windows.WaitForSingleObject(pi.Process, 0); st == windows.WAIT_OBJECT_0 {
				var code uint32
				_ = windows.GetExitCodeProcess(pi.Process, &code)
				logPath := filepath.Join(profileDir, "LocalAppData", "MidnightRoyale", "logs", "app.log")
				logData, _ := os.ReadFile(logPath)
				return fmt.Errorf("child exited early (code=%d) while waiting for %q; app.log=%q", code, needle, string(logData))
			}
			time.Sleep(35 * time.Millisecond)
		}
		scr := tracker.text()
		if len(scr) > 800 {
			scr = scr[len(scr)-800:]
		}
		return fmt.Errorf("timed out waiting for %q (absent=%q, rawlen=%d, screenTail=%q)", needle, absent, tracker.len(), scr)
	}

	stepSend := func(kind, detail string, payload []byte, expect, absent string) error {
		record(kind, detail, 0, 0)
		if err := sendBytes(payload); err != nil {
			return fmt.Errorf("send %s: %w", detail, err)
		}
		if expect != "" || absent != "" {
			if err := waitForScreen(expect, absent, 6*time.Second); err != nil {
				return fmt.Errorf("after %s: %w", detail, err)
			}
		}
		return nil
	}

	stepResize := func(w, h int, expect string) error {
		record("resize", fmt.Sprintf("%dx%d", w, h), w, h)
		tracker.Resize(w, h)
		if err := windows.ResizePseudoConsole(hPC, windows.Coord{X: int16(w), Y: int16(h)}); err != nil {
			return fmt.Errorf("ResizePseudoConsole(%d,%d): %w", w, h, err)
		}
		if expect != "" {
			if err := waitForScreen(expect, "", 6*time.Second); err != nil {
				return fmt.Errorf("after resize %dx%d: %w", w, h, err)
			}
		}
		return nil
	}

	// 1. Opening screen
	record("start", "104x40", 104, 40)
	if err := waitForScreen("E N T E R   T H E   N I G H T", "", 8*time.Second); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	// 2. Opening -> 18+ gate -> collection -> select -> intro -> game
	// Wait past the anti-repeat quiet gap and verify plain Enter accepts 18+ on native ConPTY.
	if err := stepSend("key", "Enter", []byte("\r"), "ADULT CONTENT", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	time.Sleep(350 * time.Millisecond)
	if err := stepSend("key", "Enter(18+)", []byte("\r"), "Enter: Open", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "Enter(select)", []byte("\r"), "Choose your opponent", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "Enter(intro)", []byte("\r"), "Start game", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "Enter(game)", []byte("\r"), "Hide cards", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}

	// 3. Prove SGR mouse click reaches the model inside native Windows ConPTY!
	if err := stepSend("mouse", "click-drawer(80,40)", []byte("\x1b[<0;80;40M\x1b[<0;80;40m"), "Show cards", "Hide cards"); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}

	// 4. Scroll with keyboard + mouse wheel, pause/resume, click F1: Help with mouse.
	if err := stepSend("key", "Down+Up", []byte("\x1b[B\x1b[A"), "", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	time.Sleep(120 * time.Millisecond)
	if err := stepSend("mouse", "wheel-down+up", []byte("\x1b[<65;52;15M\x1b[<64;52;15M"), "", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	time.Sleep(120 * time.Millisecond)
	if err := stepSend("key", "p(pause)", []byte("p"), "Resume", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "Esc(resume)", []byte("\x1b"), "Show cards", "Resume"); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("mouse", "click-help(97,40)", []byte("\x1b[<0;97;40M\x1b[<0;97;40m"), "Close", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "Esc(close-help)", []byte("\x1b"), "Show cards", "Close"); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}

	// 5. Dynamic resize sweep including below-minimum shrink and restore.
	for _, r := range []struct {
		w, h int
		want string
	}{
		{80, 24, "Minimum"},
		{99, 34, "Minimum"},
		{100, 35, "Show cards"},
		{141, 52, "Show cards"},
		{104, 40, "Show cards"},
	} {
		if err := stepResize(r.w, r.h, r.want); err != nil {
			return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
		}
	}

	// 6. Reopen cards and clean exit.
	if err := stepSend("key", "Space(show-cards)", []byte(" "), "Hide cards", "Show cards"); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "q(exit-screen)", []byte("q"), "Quit already?", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}
	if err := stepSend("key", "Enter(quit)", []byte("\r"), "", ""); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, err)
	}

	waitRes, err := windows.WaitForSingleObject(pi.Process, 5000)
	if err != nil || waitRes != windows.WAIT_OBJECT_0 {
		_ = windows.TerminateProcess(pi.Process, 1)
		return finalize(rep, tracker, pi.Process, closePTY, readDone, fmt.Errorf("child did not exit cleanly (wait=%d err=%v)", waitRes, err))
	}
	var exitCode uint32
	if err := windows.GetExitCodeProcess(pi.Process, &exitCode); err != nil {
		return finalize(rep, tracker, pi.Process, closePTY, readDone, fmt.Errorf("GetExitCodeProcess: %w", err))
	}
	rep.ExitCode = exitCode

	closePTY()
	select {
	case <-readDone:
	case <-time.After(3 * time.Second):
		return rep, tracker.bytes(), errors.New("stdout reader did not drain after ClosePseudoConsole")
	}

	raw := tracker.bytes()
	rep.BytesRead = len(raw)
	rep.AltExitSeen = bytes.Contains(raw, []byte("\x1b[?1049l"))
	rep.MouseOnSeen = bytes.Contains(raw, []byte("\x1b[?1003h")) || bytes.Contains(raw, []byte("\x1b[?1006h"))
	rep.RGBSeen = bytes.Contains(raw, []byte("38;2;")) || bytes.Contains(raw, []byte("48;2;"))

	if rep.ExitCode != 0 {
		return rep, raw, fmt.Errorf("non-zero exit code %d", rep.ExitCode)
	}
	if !rep.AltExitSeen {
		return rep, raw, errors.New("missing alt-screen exit sequence (\\x1b[?1049l) after quit")
	}
	return rep, raw, nil
}

func finalize(rep runReport, tracker *vtTracker, proc windows.Handle, closePTY func(), readDone <-chan struct{}, runErr error) (runReport, []byte, error) {
	_ = windows.TerminateProcess(proc, 1)
	_, _ = windows.WaitForSingleObject(proc, 2000)
	closePTY()
	select {
	case <-readDone:
	case <-time.After(2 * time.Second):
	}
	raw := tracker.bytes()
	rep.BytesRead = len(raw)
	return rep, raw, runErr
}

func safeClose(h *windows.Handle) {
	if *h != 0 && *h != windows.InvalidHandle {
		_ = windows.CloseHandle(*h)
		*h = 0
	}
}

func buildEnvBlock(profileDir string) []uint16 {
	keep := map[string]string{
		"SYSTEMROOT":   os.Getenv("SYSTEMROOT"),
		"WINDIR":       os.Getenv("WINDIR"),
		"COMSPEC":      os.Getenv("COMSPEC"),
		"PATH":         os.Getenv("PATH"),
		"USERPROFILE":  profileDir,
		"LOCALAPPDATA": filepath.Join(profileDir, "LocalAppData"),
		"APPDATA":      filepath.Join(profileDir, "AppData"),
		"HOME":         profileDir,
		"TEMP":         filepath.Join(profileDir, "Temp"),
		"TMP":          filepath.Join(profileDir, "Temp"),
		"TERM":         "xterm-256color",
		"COLORTERM":    "truecolor",
	}
	_ = os.MkdirAll(keep["LOCALAPPDATA"], 0o755)
	_ = os.MkdirAll(keep["APPDATA"], 0o755)
	_ = os.MkdirAll(keep["TEMP"], 0o755)

	keys := make([]string, 0, len(keep))
	for k := range keep {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return strings.ToUpper(keys[i]) < strings.ToUpper(keys[j]) })
	var block []uint16
	for _, k := range keys {
		v := keep[k]
		if v == "" {
			continue
		}
		u, err := syscall.UTF16FromString(k + "=" + v)
		if err != nil {
			continue
		}
		block = append(block, u...)
	}
	block = append(block, 0)
	return block
}
