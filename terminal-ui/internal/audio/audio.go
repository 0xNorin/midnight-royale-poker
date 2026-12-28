// Package audio plays the sound effects, intro music, and optional looping
// scene ambience on the local output device. Core interactive SFX are
// predecoded asynchronously into Float32LE PCM so button clicks and card cues
// start with low latency and zero UI-thread stalls. Missing output devices
// degrade to silence instead of failing the game.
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
	"runtime"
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

	// sfxPlayerBufferBytes overrides oto's 0.5 s default per-player buffer for
	// predecoded PCM SFX while staying larger than a single WASAPI/PulseAudio
	// render callback (~17.6 KB at 50 ms stereo float32) so there are zero gaps.
	sfxPlayerBufferBytes = 32768 // ~93 ms stereo float32 (4096 frames)

	// streamPlayerBufferBytes overrides oto's 0.5 s default per-player buffer
	// for streamed Vorbis tracks (music, win, ambience, cold SFX) so the first
	// samples reach the mixer rapidly while keeping ~93 ms of decode cushion.
	streamPlayerBufferBytes = 32768 // ~93 ms stereo float32 (4096 frames)

	// Headroom gains prevent float32 sum overflow (> 1.0 digital clipping) when
	// intro music or ambience overlaps with sound effects or card-slide bursts.
	musicVolume        = 0.70
	sfxVolume          = 0.72
	cardSlideVolume    = 0.55
	ambienceBaseVolume = 0.50

	ambienceCrossfade    = 1200 * time.Millisecond
	ambienceGainRamp     = 300 * time.Millisecond
	ambienceFadeStepTime = 40 * time.Millisecond

	// maxCachedSFXBytes caps PCM pre-decoding to short sound effects
	// (roughly <= 4 seconds stereo float32) so long tracks stay streamed and
	// title-screen memory stays low.
	maxCachedSFXBytes = 4 * sampleRate * channels * 4
)

// coreSFXNames lists the short, latency-critical interactive UI and table cues
// predecoded asynchronously right after the audio device opens (~765 KB PCM).
var coreSFXNames = []string{
	sfx.Blip,
	sfx.ChipLay,
	sfx.Pause,
	sfx.CardPlace,
	sfx.CardSlide,
}

func deviceBufferSize() time.Duration {
	switch runtime.GOOS {
	case "linux":
		// 40 ms keeps PulseAudio and ALSA latency snappy once SFX are
		// predecoded PCM and Vorbis streams fill full buffers.
		return 40 * time.Millisecond
	case "darwin":
		// CoreAudio splits BufferSize across 4 AudioQueue buffers (15 ms each).
		return 60 * time.Millisecond
	default:
		// 0 lets Windows WASAPI use its proven 50 ms default and keeps the
		// WinMM fallback at 6 x 4096 B (~70 ms) instead of 6 x 50 ms.
		return 0
	}
}

// player is the subset of *oto.Player the engine needs, so tests can substitute
// a fake without real audio hardware.
type player interface {
	Play()
	PauseAndStopReading()
	IsPlaying() bool
	SetVolume(float64)
	SetBufferSize(int)
}

// Engine plays sounds, music, and seamless looping ambience from Ogg Vorbis
// files. It is safe for concurrent use. When audio is unavailable the engine
// stays silent and keeps the reason in Err.
type Engine struct {
	logf         func(string, ...any)
	mu           sync.Mutex
	ready        chan struct{}
	newPlayer    func(io.Reader) player // nil until the device is ready
	enabled      bool
	initErr      error
	files        map[string][]byte
	ambienceFS   fs.FS
	pcm          map[string][]byte // cached Float32LE stereo PCM for short SFX
	decoding     map[string]bool   // background decode in flight per SFX
	players      map[string][]player
	music        player
	musicPending bool
	fadeGen      int

	ambID        string
	ambGainDB    float64
	ambTargetVol float64
	ambPlayer    player
	ambGen       int
	ambFading    map[player]struct{}
	ambPending   bool
	ambPendingID string
	ambPendingDB float64
}

var (
	_ sfx.Player         = (*Engine)(nil)
	_ sfx.AmbiencePlayer = (*Engine)(nil)
)

// New reads the sound files and starts the output device in the background, so
// startup never waits for it: Play is a no-op until the driver is ready.
func New(fsys fs.FS) *Engine {
	return NewWithLogger(fsys, log.Printf)
}

// NewWithLogger keeps asynchronous device and decoder errors off the TUI.
func NewWithLogger(fsys fs.FS, logf func(string, ...any)) *Engine {
	return NewWithAmbience(fsys, nil, logf)
}

// NewWithAmbience constructs a desktop audio engine with embedded SFX/music
// plus optional embedded seamless Ogg Vorbis ambience loops (read lazily so
// startup memory stays flat).
func NewWithAmbience(fsys fs.FS, ambienceFS fs.FS, logf func(string, ...any)) *Engine {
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
	e := newEngineFromMap(files, logf)
	e.ambienceFS = ambienceFS
	go e.start()
	return e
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
		logf:      logf,
		ready:     make(chan struct{}),
		enabled:   true,
		files:     copied,
		pcm:       map[string][]byte{},
		decoding:  map[string]bool{},
		players:   map[string][]player{},
		ambFading: map[player]struct{}{},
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
// loop.
func (e *Engine) PredecodeSFX() {
	if e == nil {
		return
	}
	e.mu.Lock()
	todo := make(map[string][]byte, len(e.files))
	for name, raw := range e.files {
		if name == sfx.Music || name == sfx.Win || len(raw) == 0 {
			continue
		}
		if _, ok := e.pcm[name]; ok {
			continue
		}
		todo[name] = raw
	}
	e.mu.Unlock()

	decodedMap := make(map[string][]byte, len(todo))
	for name, raw := range todo {
		if decoded, err := decodeAllStereo(raw); err == nil && len(decoded) <= maxCachedSFXBytes {
			decodedMap[name] = decoded
		}
	}

	e.mu.Lock()
	if e.pcm == nil {
		e.pcm = map[string][]byte{}
	}
	for name, pcm := range decodedMap {
		e.pcm[name] = pcm
	}
	e.mu.Unlock()
}

func (e *Engine) predecodeNames(names []string) {
	for _, name := range names {
		e.mu.Lock()
		raw := e.files[name]
		_, already := e.pcm[name]
		e.mu.Unlock()
		if already || len(raw) == 0 {
			continue
		}
		e.decodeAndCache(name, raw)
	}
}

func (e *Engine) decodeAndCache(name string, raw []byte) {
	decoded, err := decodeAllStereo(raw)
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.decoding, name)
	if err == nil && len(decoded) <= maxCachedSFXBytes {
		if e.pcm == nil {
			e.pcm = map[string][]byte{}
		}
		e.pcm[name] = decoded
	}
}

func (e *Engine) start() {
	defer close(e.ready)
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      sampleRate,
		ChannelCount:    channels,
		Format:          oto.FormatFloat32LE,
		BufferSize:      deviceBufferSize(),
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
	pendingMusic := e.musicPending && e.enabled
	e.musicPending = false
	pendingAmb := e.ambPending && e.enabled && e.ambPendingID != ""
	pendID := e.ambPendingID
	pendDB := e.ambPendingDB
	e.ambPending = false
	e.mu.Unlock()

	// Warm core interactive SFX asynchronously so button clicks and card cues
	// never pay Ogg Vorbis decode latency while keeping title RSS lean.
	go e.predecodeNames(coreSFXNames)

	if pendingMusic {
		e.PlayMusic()
	}
	if pendingAmb {
		e.PlayAmbience(pendID, pendDB)
	}
}

func (e *Engine) fail(err error) {
	e.mu.Lock()
	e.initErr = err
	e.musicPending = false
	e.ambPending = false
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

// SetEnabled toggles sound. Disabling stops all active effects, music, and
// ambience immediately.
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

// StopAll cancels every active effect, the intro theme, and any ambience loop.
// Used on quit.
func (e *Engine) StopAll() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.stopAllLocked()
}

// Play starts one sound asynchronously and returns immediately. It never runs
// synchronous Ogg Vorbis decoding on the caller's goroutine: predecoded SFX
// play directly from PCM, and uncached SFX stream immediately while warming
// the PCM cache in the background.
func (e *Engine) Play(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled || e.newPlayer == nil || e.files[name] == nil {
		return
	}
	var src io.Reader
	playerBuf := streamPlayerBufferBytes
	if pcm, ok := e.pcm[name]; ok {
		src = bytes.NewReader(pcm)
		playerBuf = sfxPlayerBufferBytes
	} else {
		st, err := newStream(e.files[name], false)
		if err != nil {
			e.logf("midnight-royale: %s: %v", name, err)
			return
		}
		src = st
		if name != sfx.Music && name != sfx.Win && !e.decoding[name] {
			if e.decoding == nil {
				e.decoding = map[string]bool{}
			}
			e.decoding[name] = true
			raw := e.files[name]
			go e.decodeAndCache(name, raw)
		}
	}
	if name != sfx.CardSlide {
		e.stopLocked(name)
	}
	e.pruneLocked()
	if e.totalLocked() >= maxConcurrent {
		e.dropOldestLocked()
	}
	p := e.newPlayer(src)
	p.SetBufferSize(playerBuf)
	if name == sfx.CardSlide {
		p.SetVolume(cardSlideVolume)
	} else {
		p.SetVolume(sfxVolume)
	}
	p.Play()
	e.players[name] = append(e.players[name], p)
}

// PlayMusic starts the intro theme (which plays for one minute and fades out
// smoothly to silence). If the output device is still initializing (e.g.
// Windows WASAPI COM startup), it queues playback so the theme begins as soon
// as the device is ready.
func (e *Engine) PlayMusic() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.enabled || e.files[sfx.Music] == nil {
		return
	}
	if e.newPlayer == nil {
		if e.initErr == nil {
			e.musicPending = true
		}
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
	e.musicPending = false
	e.fadeGen++
	p := e.newPlayer(src)
	p.SetBufferSize(streamPlayerBufferBytes)
	p.SetVolume(musicVolume)
	p.Play()
	e.music = p
}

// FadeMusic ramps the theme volume to silence over duration, then stops it.
// It returns immediately. Starting the music again or stopping it cancels an
// in-flight fade.
func (e *Engine) FadeMusic(d time.Duration) {
	e.mu.Lock()
	e.musicPending = false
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
	e.musicPending = false
	if e.music != nil {
		// Close does nothing in oto v3.4+: the player would keep sounding until
		// it is garbage collected.
		e.music.PauseAndStopReading()
		e.music = nil
	}
}

func ambienceVolume(gainDB float64) float64 {
	if math.IsNaN(gainDB) || math.IsInf(gainDB, 0) {
		gainDB = -6.0
	}
	if gainDB > 3.0 {
		gainDB = 3.0
	}
	if gainDB < -40.0 {
		gainDB = -40.0
	}
	v := ambienceBaseVolume * math.Pow(10, gainDB/20.0)
	if v > 0.75 {
		v = 0.75
	}
	return v
}

func (e *Engine) readAmbienceLocked(id string) ([]byte, error) {
	if e.ambienceFS == nil || id == "" {
		return nil, fs.ErrNotExist
	}
	if raw, err := fs.ReadFile(e.ambienceFS, id+".ogg"); err == nil {
		return raw, nil
	}
	return fs.ReadFile(e.ambienceFS, "ambience/"+id+".ogg")
}

// PlayAmbience starts or crossfades to one seamless looping scene ambience
// track at gainDB (relative to the -22 LUFS packed loop). Safe to call from
// the UI loop without blocking.
func (e *Engine) PlayAmbience(id string, gainDB float64) {
	if id == "" {
		e.StopAmbience(800 * time.Millisecond)
		return
	}
	e.mu.Lock()
	if !e.enabled || e.ambienceFS == nil {
		e.mu.Unlock()
		return
	}
	if e.newPlayer == nil {
		if e.initErr == nil {
			e.ambPending = true
			e.ambPendingID = id
			e.ambPendingDB = gainDB
		}
		e.mu.Unlock()
		return
	}

	target := ambienceVolume(gainDB)

	// Already playing this ambience loop: smoothly ramp gain if needed.
	if e.ambID == id && e.ambPlayer != nil && e.ambPlayer.IsPlaying() {
		fromVol := e.ambTargetVol
		e.ambGainDB = gainDB
		e.ambTargetVol = target
		e.ambGen++
		gen := e.ambGen
		p := e.ambPlayer
		e.mu.Unlock()
		if math.Abs(fromVol-target) > 0.005 {
			go e.rampAmbienceIn(p, gen, fromVol, target, ambienceGainRamp)
		}
		return
	}

	raw, err := e.readAmbienceLocked(id)
	if err != nil {
		e.mu.Unlock()
		return
	}
	st, err := newStream(raw, true)
	if err != nil {
		e.mu.Unlock()
		e.logf("midnight-royale: ambience %s: %v", id, err)
		return
	}

	oldPlayer := e.ambPlayer
	oldVol := e.ambTargetVol

	p := e.newPlayer(st)
	p.SetBufferSize(streamPlayerBufferBytes)
	p.SetVolume(0)
	p.Play()

	e.ambID = id
	e.ambGainDB = gainDB
	e.ambTargetVol = target
	e.ambPlayer = p
	e.ambGen++
	gen := e.ambGen

	if oldPlayer != nil {
		if e.ambFading == nil {
			e.ambFading = map[player]struct{}{}
		}
		e.ambFading[oldPlayer] = struct{}{}
	}
	e.mu.Unlock()

	if oldPlayer != nil {
		go e.fadeOutAmbiencePlayer(oldPlayer, oldVol, ambienceCrossfade)
	}
	go e.rampAmbienceIn(p, gen, 0, target, ambienceCrossfade)
}

// StopAmbience fades out and stops the active scene ambience loop.
func (e *Engine) StopAmbience(fade time.Duration) {
	e.mu.Lock()
	e.ambPending = false
	oldPlayer := e.ambPlayer
	oldVol := e.ambTargetVol
	e.ambPlayer = nil
	e.ambID = ""
	e.ambTargetVol = 0
	e.ambGen++
	if oldPlayer == nil {
		e.mu.Unlock()
		return
	}
	if fade <= ambienceFadeStepTime || !e.enabled || oldVol <= 0 {
		oldPlayer.PauseAndStopReading()
		e.mu.Unlock()
		return
	}
	if e.ambFading == nil {
		e.ambFading = map[player]struct{}{}
	}
	e.ambFading[oldPlayer] = struct{}{}
	e.mu.Unlock()

	go e.fadeOutAmbiencePlayer(oldPlayer, oldVol, fade)
}

func (e *Engine) rampAmbienceIn(p player, gen int, fromVol, toVol float64, d time.Duration) {
	steps := int((d + ambienceFadeStepTime/2) / ambienceFadeStepTime)
	if steps < 1 {
		steps = 1
	}
	for i := 1; i <= steps; i++ {
		vol := fromVol + (toVol-fromVol)*(float64(i)/float64(steps))
		e.mu.Lock()
		if !e.enabled || e.ambGen != gen || e.ambPlayer != p {
			e.mu.Unlock()
			return
		}
		p.SetVolume(vol)
		e.mu.Unlock()
		if i < steps {
			time.Sleep(ambienceFadeStepTime)
		}
	}
}

func (e *Engine) fadeOutAmbiencePlayer(p player, fromVol float64, d time.Duration) {
	steps := int((d + ambienceFadeStepTime/2) / ambienceFadeStepTime)
	if steps < 1 {
		steps = 1
	}
	for i := 1; i <= steps; i++ {
		vol := fromVol * (1.0 - float64(i)/float64(steps))
		e.mu.Lock()
		if _, ok := e.ambFading[p]; !ok {
			e.mu.Unlock()
			return
		}
		p.SetVolume(vol)
		e.mu.Unlock()
		if i < steps {
			time.Sleep(ambienceFadeStepTime)
		}
	}
	e.mu.Lock()
	if _, ok := e.ambFading[p]; ok {
		p.PauseAndStopReading()
		delete(e.ambFading, p)
	}
	e.mu.Unlock()
}

func (e *Engine) stopAmbienceLocked() {
	e.ambPending = false
	e.ambGen++
	e.ambID = ""
	e.ambTargetVol = 0
	if e.ambPlayer != nil {
		e.ambPlayer.PauseAndStopReading()
		e.ambPlayer = nil
	}
	for p := range e.ambFading {
		p.PauseAndStopReading()
		delete(e.ambFading, p)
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
	e.stopAmbienceLocked()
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
