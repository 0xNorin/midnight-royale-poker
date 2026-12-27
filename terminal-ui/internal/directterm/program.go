package directterm

import (
	"context"
	"encoding/base64"
	"io"
	"reflect"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
)

// BackpressureEvent reports write latency or stalls so the model can gracefully
// step down continuous living-FX cadence under congested SSH links.
type BackpressureEvent struct {
	P95Us int64
	Stall bool
}

// Program runs any tea.Model directly against an io.Reader / io.Writer terminal
// or Wish SSH session using ultraviolet.EventDecoder + Encoder (zero Bubble Tea
// string-parse overhead, 1 Write() per frame).
type Program struct {
	model     tea.Model
	in        io.Reader
	out       io.Writer
	ctx       context.Context
	cancel    context.CancelFunc
	profile   colorprofile.Profile
	initW     int
	initH     int
	filter    func(tea.Model, tea.Msg) tea.Msg
	winCh     <-chan tea.WindowSizeMsg
	onBackpr  func(BackpressureEvent)
	ignoreEOF bool
	msgCh     chan tea.Msg
	doneCh    chan struct{}
	closeOnce sync.Once
	wg        sync.WaitGroup
}

type Option func(*Program)

func WithInput(r io.Reader) Option  { return func(p *Program) { p.in = r } }
func WithOutput(w io.Writer) Option { return func(p *Program) { p.out = w } }
func WithContext(ctx context.Context) Option {
	return func(p *Program) { p.ctx, p.cancel = context.WithCancel(ctx) }
}
func WithWindowSize(w, h int) Option                  { return func(p *Program) { p.initW, p.initH = w, h } }
func WithColorProfile(cp colorprofile.Profile) Option { return func(p *Program) { p.profile = cp } }
func WithFilter(fn func(tea.Model, tea.Msg) tea.Msg) Option {
	return func(p *Program) { p.filter = fn }
}
func WithWindowSizeCh(ch <-chan tea.WindowSizeMsg) Option {
	return func(p *Program) { p.winCh = ch }
}
func WithBackpressure(fn func(BackpressureEvent)) Option {
	return func(p *Program) { p.onBackpr = fn }
}
func WithIgnoreInputEOF() Option {
	return func(p *Program) { p.ignoreEOF = true }
}

func NewProgram(m tea.Model, opts ...Option) *Program {
	ctx, cancel := context.WithCancel(context.Background())
	p := &Program{
		model:   m,
		ctx:     ctx,
		cancel:  cancel,
		profile: colorprofile.TrueColor,
		initW:   104,
		initH:   40,
		msgCh:   make(chan tea.Msg, 256),
		doneCh:  make(chan struct{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p
}

// Send delivers a message to the running program safely from another goroutine.
func (p *Program) Send(msg tea.Msg) {
	if msg == nil {
		return
	}
	select {
	case <-p.doneCh:
	case <-p.ctx.Done():
	case p.msgCh <- msg:
	}
}

// Quit stops the program cleanly.
func (p *Program) Quit() {
	p.Send(tea.QuitMsg{})
}

func (p *Program) execCmd(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		msg := cmd()
		if msg == nil {
			return
		}
		p.dispatchCmdMsg(msg)
	}()
}

func (p *Program) dispatchCmdMsg(msg tea.Msg) {
	switch v := msg.(type) {
	case tea.BatchMsg:
		for _, c := range v {
			p.execCmd(c)
		}
	default:
		// Handle unexported tea.sequenceMsg ([]tea.Cmd) cleanly if used by tea.Sequence.
		rv := reflect.ValueOf(msg)
		if rv.IsValid() && rv.Kind() == reflect.Slice && rv.Type().Name() == "sequenceMsg" {
			for i := range rv.Len() {
				c, _ := rv.Index(i).Interface().(tea.Cmd)
				if c == nil {
					continue
				}
				select {
				case <-p.ctx.Done():
					return
				case <-p.doneCh:
					return
				default:
				}
				if sub := c(); sub != nil {
					p.dispatchCmdMsg(sub)
				}
			}
			return
		}
		p.Send(msg)
	}
}

func translateUVEvents(ev uv.Event, dst []tea.Msg) []tea.Msg {
	switch e := ev.(type) {
	case uv.MultiEvent:
		for _, sub := range e {
			dst = translateUVEvents(sub, dst)
		}
		return dst
	case uv.KeyPressEvent:
		return append(dst, tea.KeyPressMsg(tea.Key{
			Text:        e.Text,
			Mod:         tea.KeyMod(e.Mod),
			Code:        e.Code,
			ShiftedCode: e.ShiftedCode,
			BaseCode:    e.BaseCode,
			IsRepeat:    e.IsRepeat,
		}))
	case uv.KeyReleaseEvent:
		return append(dst, tea.KeyReleaseMsg(tea.Key{
			Text:        e.Text,
			Mod:         tea.KeyMod(e.Mod),
			Code:        e.Code,
			ShiftedCode: e.ShiftedCode,
			BaseCode:    e.BaseCode,
			IsRepeat:    e.IsRepeat,
		}))
	case uv.MouseWheelEvent:
		return append(dst, tea.MouseWheelMsg(tea.Mouse{
			X: e.X, Y: e.Y, Button: tea.MouseButton(e.Button), Mod: tea.KeyMod(e.Mod),
		}))
	case uv.MouseClickEvent:
		return append(dst, tea.MouseClickMsg(tea.Mouse{
			X: e.X, Y: e.Y, Button: tea.MouseButton(e.Button), Mod: tea.KeyMod(e.Mod),
		}))
	case uv.MouseReleaseEvent:
		return append(dst, tea.MouseReleaseMsg(tea.Mouse{
			X: e.X, Y: e.Y, Button: tea.MouseButton(e.Button), Mod: tea.KeyMod(e.Mod),
		}))
	case uv.MouseMotionEvent:
		return append(dst, tea.MouseMotionMsg(tea.Mouse{
			X: e.X, Y: e.Y, Button: tea.MouseButton(e.Button), Mod: tea.KeyMod(e.Mod),
		}))
	case uv.WindowSizeEvent:
		return append(dst, tea.WindowSizeMsg{Width: e.Width, Height: e.Height})
	case uv.FocusEvent:
		return append(dst, tea.FocusMsg{})
	case uv.BlurEvent:
		return append(dst, tea.BlurMsg{})
	case uv.PasteEvent:
		return append(dst, tea.PasteMsg{Content: e.Content})
	default:
		return dst
	}
}

func extractClipboardMsg(msg tea.Msg) (string, bool) {
	if msg == nil {
		return "", false
	}
	rt := reflect.TypeOf(msg)
	if rt.Kind() == reflect.String && rt.Name() == "setClipboardMsg" {
		return reflect.ValueOf(msg).String(), true
	}
	return "", false
}

// Run executes the interactive event + direct ANSI render loop until Quit or EOF.
func (p *Program) Run() (tea.Model, error) {
	defer p.closeOnce.Do(func() {
		close(p.doneCh)
		p.cancel()
	})

	enc := NewEncoder(p.profile)
	mouseOn := true
	titleSet := ""
	altEntered := false

	writeRaw := func(b []byte) error {
		if p.out == nil || len(b) == 0 {
			return nil
		}
		_, err := p.out.Write(b)
		return err
	}

	// Enter alt-screen, disable autowrap (?7l so writing the bottom-right cell
	// can never scroll row 0 off the top), hide cursor, enable SGR all-motion
	// mouse + focus + bracketed paste reporting.
	if p.out != nil {
		altEntered = true
		_ = writeRaw([]byte("\x1b[?1049h\x1b[?7l\x1b[?25l\x1b[?1003h\x1b[?1006h\x1b[?1004h\x1b[?2004h\x1b[0m\x1b[2J\x1b[H"))
	}
	defer func() {
		if altEntered {
			_ = writeRaw([]byte("\x1b[r\x1b[?2004l\x1b[?1004l\x1b[?1006l\x1b[?1003l\x1b[0m\x1b[?25h\x1b[?7h\x1b[?1049l"))
		}
	}()

	// Input reader goroutine feeding coalesced byte chunks into rawInCh
	rawInCh := make(chan []byte, 64)
	if p.in != nil {
		go func() {
			defer close(rawInCh)
			var buf [2048]byte
			for {
				n, err := p.in.Read(buf[:])
				if n > 0 {
					cp := make([]byte, n)
					copy(cp, buf[:n])
					select {
					case rawInCh <- cp:
					case <-p.ctx.Done():
						return
					case <-p.doneCh:
						return
					}
				}
				if err != nil {
					return
				}
			}
		}()
	} else {
		close(rawInCh)
	}

	// Backpressure telemetry window (2s sliding p95 + 250ms stall detector)
	winStart := time.Now()
	writeUs := make([]int64, 0, 128)
	recordWrite := func(dur time.Duration) {
		if p.onBackpr == nil {
			return
		}
		us := dur.Microseconds()
		writeUs = append(writeUs, us)
		if dur > 250*time.Millisecond {
			p.onBackpr(BackpressureEvent{P95Us: us, Stall: true})
		}
		if time.Since(winStart) >= 2*time.Second {
			if len(writeUs) > 0 {
				slices.Sort(writeUs)
				idx := min(len(writeUs)-1, (len(writeUs)*95+99)/100)
				p95 := writeUs[idx]
				p.onBackpr(BackpressureEvent{P95Us: p95, Stall: false})
			}
			writeUs = writeUs[:0]
			winStart = time.Now()
		}
	}

	renderNow := func() error {
		if p.out == nil {
			return nil
		}
		var frame DirectFrame
		var release func()
		if dm, ok := p.model.(DirectModel); ok {
			frame, release = dm.RenderDirect()
		} else {
			v := p.model.View()
			frame = DirectFrame{
				W:            max(1, p.initW),
				H:            max(1, p.initH),
				Title:        v.WindowTitle,
				AltScreen:    v.AltScreen,
				MouseMotion:  v.MouseMode != tea.MouseModeNone,
				ReportFocus:  v.ReportFocus,
				FallbackANSI: v.Content,
			}
		}
		if release != nil {
			defer release()
		}

		bp := acquireBuf(max(16<<10, frame.W*frame.H*16))
		defer releaseBuf(bp)
		out := (*bp)[:0]

		// Toggle mouse mode dynamically (e.g. exitScreen disables mouse so OSC 8 links are clickable)
		if frame.MouseMotion != mouseOn {
			mouseOn = frame.MouseMotion
			if mouseOn {
				out = append(out, "\x1b[?1003h\x1b[?1006h"...)
			} else {
				out = append(out, "\x1b[?1006l\x1b[?1003l"...)
			}
		}
		if frame.Title != "" && frame.Title != titleSet {
			titleSet = frame.Title
			out = append(out, "\x1b]2;"...)
			out = append(out, frame.Title...)
			out = append(out, '\x07')
		}

		diffBP := acquireBuf(max(16<<10, frame.W*frame.H*16))
		defer releaseBuf(diffBP)
		encoded := enc.Encode(*diffBP, frame)
		if len(encoded) > 0 {
			out = append(out, encoded...)
		}
		if len(out) == 0 {
			return nil
		}
		w0 := time.Now()
		_, err := p.out.Write(out)
		recordWrite(time.Since(w0))
		return err
	}

	applyMsg := func(msg tea.Msg) (quit bool, dirty bool) {
		if msg == nil {
			return false, false
		}
		if _, ok := msg.(tea.QuitMsg); ok {
			return true, false
		}
		if clip, ok := extractClipboardMsg(msg); ok {
			b64 := base64.StdEncoding.EncodeToString([]byte(clip))
			_ = writeRaw([]byte("\x1b]52;c;" + b64 + "\x07"))
			return false, false
		}
		if p.filter != nil {
			msg = p.filter(p.model, msg)
			if msg == nil {
				return false, false
			}
		}
		if _, ok := msg.(tea.QuitMsg); ok {
			return true, false
		}
		if ws, ok := msg.(tea.WindowSizeMsg); ok && ws.Width > 0 && ws.Height > 0 {
			p.initW, p.initH = ws.Width, ws.Height
			enc.Invalidate()
		}
		var cmd tea.Cmd
		p.model, cmd = p.model.Update(msg)
		if cmd != nil {
			p.execCmd(cmd)
		}
		return false, true
	}

	// Bootstrap: deliver initial window size and run Init()
	if p.initW > 0 && p.initH > 0 {
		if quit, _ := applyMsg(tea.WindowSizeMsg{Width: p.initW, Height: p.initH}); quit {
			return p.model, nil
		}
	}
	if initCmd := p.model.Init(); initCmd != nil {
		p.execCmd(initCmd)
	}
	if err := renderNow(); err != nil {
		return p.model, err
	}

	var evDec uv.EventDecoder
	var inBuf []byte
	var pasteBuf []byte
	var translated [8]tea.Msg
	inOpen := p.in != nil

	const escTimeout = 50 * time.Millisecond
	escTimer := time.NewTimer(escTimeout)
	if !escTimer.Stop() {
		select {
		case <-escTimer.C:
		default:
		}
	}
	defer escTimer.Stop()
	escTimerActive := false
	armEscTimer := func() {
		if !escTimer.Stop() && escTimerActive {
			select {
			case <-escTimer.C:
			default:
			}
		}
		escTimer.Reset(escTimeout)
		escTimerActive = true
	}
	stopEscTimer := func() {
		if escTimerActive {
			if !escTimer.Stop() {
				select {
				case <-escTimer.C:
				default:
				}
			}
			escTimerActive = false
		}
	}

	// decodeInBuf mirrors ultraviolet.TerminalReader's escape-sequence timeout:
	// when expired is false, an incomplete ESC prefix (len <= 2) or UnknownEvent
	// waits up to escTimeout (50ms) for the remaining bytes of split CSI arrows
	// or SGR mouse packets over SSH/WSL2 instead of mis-decoding them as garbage.
	decodeInBuf := func(expired bool) (quit bool, dirty bool) {
		for len(inBuf) > 0 {
			esc := inBuf[0] == 0x1b
			n, ev := evDec.Decode(inBuf)
			if n == 0 {
				break
			}
			if pasteBuf != nil {
				if _, isEnd := ev.(uv.PasteEndEvent); isEnd {
					inBuf = inBuf[n:]
					content := string(pasteBuf)
					pasteBuf = nil
					q, d := applyMsg(tea.PasteMsg{Content: content})
					if q {
						return true, dirty
					}
					if d {
						dirty = true
					}
					continue
				}
				if _, isUnk := ev.(uv.UnknownEvent); isUnk && !expired {
					break
				}
				if esc && n <= 2 && !expired {
					break
				}
				pasteBuf = append(pasteBuf, inBuf[:n]...)
				inBuf = inBuf[n:]
				continue
			}
			switch ev.(type) {
			case uv.UnknownEvent:
				if !expired {
					return false, dirty
				}
				inBuf = inBuf[n:]
				continue
			case uv.PasteStartEvent:
				pasteBuf = make([]byte, 0, 64)
				inBuf = inBuf[n:]
				continue
			case uv.PasteEndEvent:
				inBuf = inBuf[n:]
				continue
			}
			if esc && n <= 2 && !expired {
				break
			}
			inBuf = inBuf[n:]
			msgs := translateUVEvents(ev, translated[:0])
			for _, msg := range msgs {
				q, d := applyMsg(msg)
				if q {
					return true, dirty
				}
				if d {
					dirty = true
				}
			}
		}
		if len(inBuf) > 0 {
			armEscTimer()
		} else {
			stopEscTimer()
		}
		return false, dirty
	}

	for {
		var dirty bool
		select {
		case <-p.ctx.Done():
			return p.model, nil

		case <-escTimer.C:
			escTimerActive = false
			quit, d := decodeInBuf(true)
			if quit {
				return p.model, nil
			}
			dirty = d

		case ws, ok := <-p.winCh:
			if !ok {
				p.winCh = nil
				continue
			}
			// Coalesce burst resizes
			for {
				select {
				case ws2, ok2 := <-p.winCh:
					if !ok2 {
						p.winCh = nil
						goto applyResize
					}
					ws = ws2
				default:
					goto applyResize
				}
			}
		applyResize:
			quit, d := applyMsg(ws)
			if quit {
				return p.model, nil
			}
			dirty = d

		case chunk, ok := <-rawInCh:
			if !ok {
				stopEscTimer()
				if len(inBuf) > 0 {
					quit, d := decodeInBuf(true)
					if quit {
						return p.model, nil
					}
					if d {
						_ = renderNow()
					}
				}
				if inOpen && !p.ignoreEOF {
					return p.model, nil
				}
				rawInCh = nil
				continue
			}
			inBuf = append(inBuf, chunk...)
			// Coalesce all immediately available input chunks before rendering 1 frame!
			for {
				select {
				case more, ok2 := <-rawInCh:
					if !ok2 {
						goto decodeInput
					}
					inBuf = append(inBuf, more...)
				default:
					goto decodeInput
				}
			}
		decodeInput:
			quit, d := decodeInBuf(false)
			if quit {
				return p.model, nil
			}
			dirty = d

		case msg := <-p.msgCh:
			quit, d := applyMsg(msg)
			if quit {
				return p.model, nil
			}
			dirty = d
			// Drain queued non-blocking messages so batched ticks render in 1 write!
			for range 16 {
				select {
				case m2 := <-p.msgCh:
					q2, d2 := applyMsg(m2)
					if q2 {
						return p.model, nil
					}
					if d2 {
						dirty = true
					}
				default:
					goto maybeRender
				}
			}
		}

	maybeRender:
		if dirty {
			if err := renderNow(); err != nil {
				return p.model, err
			}
		}
	}
}
