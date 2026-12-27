// Package sshserver wraps the current Midnight Royale game in a thin Wish SSH
// server. It serves the exact same game code, artwork, opponents, and rules as
// the offline desktop client — no separate guest edition, no accounts, no
// paywalls, and no server-side audio device or embedded audio files.
package sshserver

import (
	"fmt"
	"time"

	"github.com/charmbracelet/colorprofile"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/ui"
)

const (
	DefaultListen      = "127.0.0.1:22222"
	DefaultHostKeyPath = ".mrssh/id_ed25519"
	DefaultMaxSessions = 32
	DefaultIdleTimeout = 15 * time.Minute
	DefaultMaxTimeout  = 2 * time.Hour
	DefaultRateEvery   = 500 * time.Millisecond
	DefaultRateBurst   = 8
	DefaultMaxWidth    = 240
	DefaultMaxHeight   = 100
)

// Config defines the runtime settings of the local/hosted Wish SSH server.
type Config struct {
	Listen         string
	HostKeyPath    string
	RequireHostKey bool
	MaxSessions    int
	IdleTimeout    time.Duration
	MaxTimeout     time.Duration
	RateEvery      time.Duration
	RateBurst      int
	MaxWidth       int
	MaxHeight      int
	Colors         string // truecolor, 256, 16
	Renderer       string // "direct" (default pure-Go ANSI) or "legacy" (Bubble Tea string parser)
	ASCII          bool
	ReducedMotion  bool
	Direct         bool // skip lobby menu and launch straight into Midnight Royale

	// DeterministicSeed is strictly for isolated test/parity runs; zero uses
	// crypto/rand just like production desktop play.
	DeterministicSeed int64

	// AllowSeededProfileForTest is strictly for isolated Go acceptance tests
	// exercising deterministic hands against a temporary profile store. It is
	// never bound to any CLI flag or environment variable.
	AllowSeededProfileForTest bool

	// AudioProvider optionally attaches a per-session local-audio pairing
	// bridge (nil disables optional SSH audio completely).
	AudioProvider AudioSessionProvider

	// ProfileProvider optionally attaches a per-session online player profile
	// provider (nil preserves legacy ephemeral-only SSH sessions).
	ProfileProvider profile.Provider

	// HighScores optionally provides read-only public Top 10 collection
	// leaderboards for the Collection screen (nil shows an unavailable state).
	HighScores ui.HighScoresFetcher
}

// Defaults fills unset Config fields with safe loopback-only defaults.
func (c Config) WithDefaults() Config {
	if c.Listen == "" {
		c.Listen = DefaultListen
	}
	if c.HostKeyPath == "" {
		c.HostKeyPath = DefaultHostKeyPath
	}
	if c.MaxSessions == 0 {
		c.MaxSessions = DefaultMaxSessions
	}
	if c.IdleTimeout == 0 {
		c.IdleTimeout = DefaultIdleTimeout
	}
	if c.MaxTimeout == 0 {
		c.MaxTimeout = DefaultMaxTimeout
	}
	if c.MaxWidth <= 0 {
		c.MaxWidth = DefaultMaxWidth
	}
	if c.MaxHeight <= 0 {
		c.MaxHeight = DefaultMaxHeight
	}
	if c.Colors == "" {
		c.Colors = "truecolor"
	}
	if c.Renderer == "" {
		c.Renderer = "direct"
	}
	return c
}

// Validate checks Config bounds and returns the resolved color profile.
func (c Config) Validate() (colorprofile.Profile, error) {
	if c.MaxSessions < 1 {
		return 0, fmt.Errorf("sshserver: max-sessions must be >= 1, got %d", c.MaxSessions)
	}
	if c.IdleTimeout < 0 || c.MaxTimeout < 0 {
		return 0, fmt.Errorf("sshserver: timeouts must be non-negative")
	}
	switch c.Renderer {
	case "", "direct", "legacy":
	default:
		return 0, fmt.Errorf("sshserver: unknown renderer %q (want direct, legacy)", c.Renderer)
	}
	switch c.Colors {
	case "truecolor":
		return colorprofile.TrueColor, nil
	case "256":
		return colorprofile.ANSI256, nil
	case "16":
		return colorprofile.ANSI, nil
	default:
		return 0, fmt.Errorf("sshserver: unknown colors %q (want truecolor, 256, 16)", c.Colors)
	}
}
