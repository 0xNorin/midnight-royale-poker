// Package sfx names the game's sounds and describes what can play them. The game
// logic only knows this package, never an audio device.
package sfx

import "time"

const (
	CardPlace    = "card-place"
	CardShuffle  = "card-shuffle"
	CardSlide    = "card-slide"
	ChipLay      = "chip-lay"
	Blip         = "blip"
	Lost         = "lost"
	TurnWin      = "turn-win"
	NewGameStart = "new-game-start"
	Win          = "win"
	Pause        = "esc"

	// Music is the looping intro theme.
	Music = "intro-music"
)

// Giggles lists the shared pool of optional portrait transition laugh cues.
var Giggles = []string{
	"giggle-001", "giggle-002", "giggle-003", "giggle-004", "giggle-005", "giggle-006",
	"giggle-007", "giggle-008", "giggle-009", "giggle-010", "giggle-011", "giggle-012",
	"giggle-013", "giggle-014", "giggle-015", "giggle-016", "giggle-017", "giggle-018",
}

// AmbienceNames lists the 15 predefined seamless Opus background ambience loops.
var AmbienceNames = []string{
	"arcade",
	"bar",
	"calm-outside-lobby",
	"coastal",
	"cocktail-bar",
	"cold-outdoor",
	"fireplace",
	"harbour",
	"lobby",
	"nighttime-outdoor",
	"outdoor-rink",
	"pool-hall",
	"rain-city",
	"tropical-evening",
	"water",
}

// Names lists every sound effect.
var Names = append([]string{CardPlace, CardShuffle, CardSlide, ChipLay, Blip, Lost, TurnWin, NewGameStart, Win, Pause}, Giggles...)

// Player plays sounds without ever blocking the game.
type Player interface {
	Play(name string)
	Stop(name string)
	PlayMusic()
	FadeMusic(time.Duration)
	StopMusic()
	SetEnabled(bool)
}

// AmbiencePlayer is optionally implemented by Players that support seamless
// per-scene looping background ambience tracks (Opus in SSH browser audio).
type AmbiencePlayer interface {
	PlayAmbience(id string, gainDB float64)
	StopAmbience(fade time.Duration)
}

// AudioPairInfo describes an optional SSH sound pack and session pairing details.
type AudioPairInfo struct {
	Enabled         bool
	PageURL         string
	PairCode        string
	SFXPackBytes    int64
	MusicPackBytes  int64
	TotalPackBytes  int64
	CodecSummary    string
	ClientConnected bool
}

// AudioSession is the per-connection optional local-audio handle used by SSH
// sessions. Every method must be non-blocking and safe for concurrent calls.
type AudioSession interface {
	Player
	PairInfo() AudioPairInfo
	Connected() bool
	SetOnPaired(fn func())
	Close()
}

// AudioSessionProvider creates one isolated AudioSession per SSH connection.
type AudioSessionProvider interface {
	NewSession() AudioSession
}
