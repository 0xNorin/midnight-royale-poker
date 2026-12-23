// Package audio plays the sound effects and the intro music on the local output
// device. Files are decoded while they play, so nothing is unpacked in advance.
// Every operation is non-blocking for the Bubble Tea update loop, and a missing
// output device degrades to silence instead of failing the game.
package audio

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"math"
	"sync"
	"time"

	"github.com/ebitengine/oto/v3"
	"github.com/jfreymuth/oggvorbis"

	"midnight-royale/internal/sfx"
)

const (
	sampleRate    = 44100
	channels      = 2 // mono files are played on both
	maxConcurrent = 8

	// deviceBufferSize gives PulseAudio/WSLg and Windows WinMM enough headroom
	// to avoid buffer-underrun crackles without noticeable UI delay.
	deviceBufferSize = 150 * time.Millisecond

	// Headroom gains prevent float32 sum overflow (> 1.0 digital clipping) when
	// intro music overlaps with sound effects or rapid card-slide bursts.
	musicVolume     = 0.70
	sfxVolume       = 0.72
	cardSlideVolume = 0.55

	// maxCachedSFXBytes caps lazy PCM pre-decoding to short sound effects
	// (roughly <= 4 seconds stereo float32) so long tracks stay streamed and
	// title-screen memory stays low.
	maxCachedSFXBytes = 4 * sampleRate * channels * 4
)

// player is the subset of *oto.Player the engine needs, so tests can substitute
// a fake without real audio hardware.
type player interface {
	Play()
	PauseAndStopReading()
	IsPlaying() bool
	SetVolume(float64)
}

// Engine plays sounds from ogg files. It is safe for concurrent use. When audio
// is unavailable the engine stays silent and keeps the reason in Err.
type Engine struct {
	logf      func(string, ...any)
	mu        sync.Mutex
	ready     chan struct{}
	newPlayer func(io.Reader) player // nil until the device is ready
	enabled   bool
	initErr   error
	files     map[string][]byte
	pcm       map[string][]byte // lazily decoded Float32LE stereo PCM for short SFX
	players   map[string][]player
	music     player
	fadeGen   int
}

var _ sfx.Player = (*Engine)(nil)

// New reads the sound files and starts the output device in the background, so
// startup never waits for it: Play is a no-op until the driver is ready.
func New(fsys fs.FS) *Engine {
	return NewWithLogger(fsys, log.Printf)
}

// NewWithLogger keeps asynchronous device and decoder errors off the TUI.
func NewWithLogger(fsys fs.FS, logf func(string, ...any)) *Engine {
	files := make(map[string][]byte, len(sfx.Names)+1)
	for _, name := range append([]string{sfx.Music}, sfx.Names...) {
		raw, err := fs.ReadFile(fsys, name+".ogg")
		if err != nil {
			e := &Engine{logf: logf, ready: make(chan struct{}), enabled: true, files: map[string][]byte{}, players: map[string][]player{}}
			e.fail(err)
			close(e.ready)
			return e
		}
		files[name] = raw
	}
	return NewFromMap(files, logf)
}

// NewFromMap constructs an audio engine from pre-loaded Ogg Vorbis track bytes
// keyed by sound ID (from internal/sfx). It starts the output device in the
// background so callers never block.
func NewFromMap(files map[string][]byte, logf func(string, ...any)) *Engine {
	e := newEngineFromMap(files, logf)
	go e.start()
	return e
}

func newEngineFromMap(files map[string][]byte, logf func(string, ...any)) *Engine {
	if logf == nil {
		logf = log.Printf
	}
	copied := make(map[string][]byte, len(files))
	for k, v := range files {
		if len(v) > 0 {
			copied[k] = v
		}
	}
	return &Engine{
		logf:    logf,
		ready:   make(chan struct{}),
		enabled: true,
		files:   copied,
		pcm:     map[string][]byte{},
		players: map[string][]player{},
	}
}

// WaitReady blocks until the background audio output device finishes
// initializing (or fails), or until timeout elapses.
func (e *Engine) WaitReady(timeout time.Duration) {
	if e == nil || e.ready == nil {
		return
	}
	if timeout <= 0 {
		<-e.ready
		return
	}
	select {
	case <-e.ready:
	case <-time.After(timeout):
	}
}

// PredecodeSFX decodes short sound effects into clean stereo Float32LE PCM up
// front so every playback starts with zero Vorbis decode work on the audio
// loop (used by the standalone SSH audio helper).
func (e *Engine) PredecodeSFX() {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.pcm == nil {
		e.pcm = map[string][]byte{}
	}
	for name, raw := range e.files {
		if name == sfx.Music || name == sfx.Win || len(raw) == 0 {
			continue
		}
		if _, ok := e.pcm[name]; ok {
			continue
		}
		if decoded, err := decodeAllStereo(raw); err == nil && len(decoded) <= maxCachedSFXBytes {
			e.pcm[name] = decoded
		}
	}
}

func (e *Engine) start() {
	defer close(e.ready)
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      sampleRate,
		ChannelCount:    channels,
		Format:          oto.FormatFloat32LE,
		BufferSize:      deviceBufferSize,
		ApplicationName: "Midnight Royale",
	})
	if err != nil {
		e.fail(err)
		return
	}
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		e.fail(errors.New("audio: output device initialization timed out"))
		return
	}
	if err := ctx.Err(); err != nil {
		e.fail(err)
		return
	}
	e.mu.Lock()
	e.newPlayer = func(r io.Reader) player { return ctx.NewPlayer(r) }
	e.mu.Unlock()
}

func (e *Engine) fail(err error) {
	e.mu.Lock()
	e.initErr = err
	e.mu.Unlock()
	e.logf("midnight-royale: audio disabled: %v", err)
}

// Err returns why audio is unavailable, or nil when playback works.
func (e *Engine) Err() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.initErr
}

// Enabled reports whether sound effects are turned on.
func (e *Engine) Enabled() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.enabled
}

// SetEnabled toggles sound. Disabling stops all active effects and music
// immediately.
func (e *Engine) SetEnabled(on bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.enabled = on
	if !on {
		e.stopAllLocked()
	}
}

// Stop cancels any active playback of one named sound.
func (e *Engine) Stop(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopLocked(name)
}

// StopAll cancels every active effect and the theme. Used on quit.
func (e *Engine) StopAll() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopAllLocked()
}

// Play starts one sound asynchronously and returns immediately. It is a no-op
// when sound is disabled or audio is unavailable, and it bounds concurrent
// playback so rapid input cannot build an increasingly loud queue. Non-slide
// sounds replace any still-playing copy of themselves rather than stacking.
func (e *Engine) Play(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled || e.newPlayer == nil || e.files[name] == nil {
		return
	}
	var src io.Reader
	if pcm, ok := e.pcm[name]; ok {
		src = bytes.NewReader(pcm)
	} else if name != sfx.Music && name != sfx.Win {
		// Decode short SFX once into clean Float32LE stereo PCM so subsequent
		// plays never run Ogg Vorbis decoding inside oto's mixing loop.
		if decoded, err := decodeAllStereo(e.files[name]); err == nil && len(decoded) <= maxCachedSFXBytes {
			if e.pcm == nil {
				e.pcm = map[string][]byte{}
			}
			e.pcm[name] = decoded
			src = bytes.NewReader(decoded)
		}
	}
	if src == nil {
		st, err := newStream(e.files[name], false)
		if err != nil {
			e.logf("midnight-royale: %s: %v", name, err)
			return
		}
		src = st
	}
	if name != sfx.CardSlide {
		e.stopLocked(name)
	}
	e.pruneLocked()
	if e.totalLocked() >= maxConcurrent {
		e.dropOldestLocked()
	}
	p := e.newPlayer(src)
	if name == sfx.CardSlide {
		p.SetVolume(cardSlideVolume)
	} else {
		p.SetVolume(sfxVolume)
	}
	p.Play()
	e.players[name] = append(e.players[name], p)
}

// PlayMusic starts the intro theme (which plays for one minute and fades out
// smoothly to silence). It is a no-op when sound is disabled, audio is
// unavailable or the theme is already playing.
func (e *Engine) PlayMusic() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled || e.newPlayer == nil || e.files[sfx.Music] == nil {
		return
	}
	if e.music != nil && e.music.IsPlaying() {
		return
	}
	src, err := newStream(e.files[sfx.Music], false)
	if err != nil {
		e.logf("midnight-royale: intro music: %v", err)
		return
	}
	e.fadeGen++
	p := e.newPlayer(src)
	p.SetVolume(musicVolume)
	p.Play()
	e.music = p
}

// FadeMusic ramps the theme volume to silence over duration, then stops it.
// It returns immediately. Starting the music again or stopping it cancels an
// in-flight fade.
func (e *Engine) FadeMusic(d time.Duration) {
	e.mu.Lock()
	if e.music == nil {
		e.mu.Unlock()
		return
	}
	e.fadeGen++
	gen := e.fadeGen
	p := e.music
	e.mu.Unlock()
	steps := int((d + 50*time.Millisecond) / (100 * time.Millisecond))
	if steps < 1 {
		steps = 1
	}
	go func() {
		for i := 1; i <= steps; i++ {
			vol := musicVolume * (1.0 - float64(i)/float64(steps))
			e.mu.Lock()
			if e.fadeGen != gen || e.music != p {
				e.mu.Unlock()
				return
			}
			p.SetVolume(vol)
			e.mu.Unlock()
			time.Sleep(100 * time.Millisecond)
		}
		e.mu.Lock()
		if e.fadeGen == gen && e.music == p {
			e.stopMusicLocked()
		}
		e.mu.Unlock()
	}()
}

// StopMusic stops the intro theme immediately with no fade.
func (e *Engine) StopMusic() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.fadeGen++
	e.stopMusicLocked()
}

func (e *Engine) stopMusicLocked() {
	if e.music != nil {
		// Close does nothing in oto v3.4+: the player would keep sounding until
		// it is garbage collected.
		e.music.PauseAndStopReading()
		e.music = nil
	}
}

func (e *Engine) totalLocked() int {
	n := 0
	for _, ps := range e.players {
		n += len(ps)
	}
	return n
}

func (e *Engine) pruneLocked() {
	for name, ps := range e.players {
		kept := ps[:0]
		for _, p := range ps {
			if p.IsPlaying() {
				kept = append(kept, p)
			}
		}
		if len(kept) == 0 {
			delete(e.players, name)
		} else {
			e.players[name] = kept
		}
	}
}

func (e *Engine) dropOldestLocked() {
	for name, ps := range e.players {
		// UI/deal bursts must not cut off the one-shot victory fanfare.
		if name == sfx.Win {
			continue
		}
		if len(ps) > 0 {
			ps[0].PauseAndStopReading()
			ps = ps[1:]
			if len(ps) == 0 {
				delete(e.players, name)
			} else {
				e.players[name] = ps
			}
			return
		}
	}
}

func (e *Engine) stopLocked(name string) {
	for _, p := range e.players[name] {
		p.PauseAndStopReading()
	}
	delete(e.players, name)
}

func (e *Engine) stopAllLocked() {
	for name := range e.players {
		e.stopLocked(name)
	}
	e.fadeGen++
	e.stopMusicLocked()
}

// stream decodes an ogg file into the device's sample format as it is read.
type stream struct {
	file    []byte
	loop    bool
	dec     *oggvorbis.Reader
	samples []float32
}

func newStream(file []byte, loop bool) (*stream, error) {
	s := &stream{file: file, loop: loop}
	return s, s.rewind()
}

func (s *stream) rewind() error {
	dec, err := oggvorbis.NewReader(bytes.NewReader(s.file))
	if err != nil {
		return err
	}
	if dec.SampleRate() != sampleRate || dec.Channels() < 1 || dec.Channels() > channels {
		return fmt.Errorf("unsupported format: %d Hz, %d channels", dec.SampleRate(), dec.Channels())
	}
	s.dec = dec
	return nil
}

func decodeAllStereo(file []byte) ([]byte, error) {
	st, err := newStream(file, false)
	if err != nil {
		return nil, err
	}
	return io.ReadAll(st)
}

func (s *stream) Read(p []byte) (int, error) {
	frames := len(p) / (4 * channels)
	if frames == 0 {
		return 0, nil
	}
	ch := s.dec.Channels()
	wantBytes := frames * 4 * channels
	out := p[:0]
	for len(out) < wantBytes {
		remFrames := (wantBytes - len(out)) / (4 * channels)
		need := remFrames * ch
		if cap(s.samples) < need {
			s.samples = make([]float32, need)
		}
		n, err := s.dec.Read(s.samples[:need])
		for i := range n {
			bits := math.Float32bits(s.samples[i])
			for range channels / ch {
				out = binary.LittleEndian.AppendUint32(out, bits)
			}
		}
		if err == io.EOF {
			if s.loop {
				if rerr := s.rewind(); rerr != nil {
					return len(out), rerr
				}
				continue
			}
			return len(out), io.EOF
		}
		if err != nil {
			return len(out), err
		}
		if n == 0 {
			break
		}
	}
	return len(out), nil
}
