package sshserver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/ssh"
	"charm.land/wish/v2"
	"charm.land/wish/v2/bubbletea"
	"charm.land/wish/v2/ratelimiter"
	"github.com/charmbracelet/colorprofile"
	gossh "golang.org/x/crypto/ssh"
	"golang.org/x/time/rate"

	"midnight-royale/internal/directterm"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/ui"
)

// Stats holds live operational counters for tests and load monitoring.
type Stats struct {
	ActiveSessions     int64 `json:"active_sessions"`
	TotalSessions      int64 `json:"total_sessions"`
	RejectedCapacity   int64 `json:"rejected_capacity"`
	RejectedNonPTY     int64 `json:"rejected_non_pty"`
	RejectedCommand    int64 `json:"rejected_command"`
	PeakActiveSessions int64 `json:"peak_active_sessions"`
}

// Server is a self-contained Wish SSH server instance bound to a net.Listener.
type Server struct {
	cfg      Config
	profile  colorprofile.Profile
	assets   *ui.Assets
	sshSrv   *ssh.Server
	ln       net.Listener
	limiter  *sessionLimiter
	hostPub  gossh.PublicKey
	logf     func(string, ...any)
	serveErr chan error

	active     atomic.Int64
	total      atomic.Int64
	peak       atomic.Int64
	rejCap     atomic.Int64
	rejNonPTY  atomic.Int64
	rejCommand atomic.Int64
}

type sessionLimiter struct {
	sem chan struct{}
}

func (l *sessionLimiter) tryAcquire() bool {
	select {
	case l.sem <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *sessionLimiter) release() {
	<-l.sem
}

// ensureHostKey loads or generates an Ed25519 SSH host key with strict 0700/0600
// permissions and returns its parsed public key for pinned known_hosts tests.
func ensureHostKey(path string, requireExisting bool) (gossh.PublicKey, error) {
	if _, err := os.Stat(path); err != nil {
		if requireExisting {
			return nil, fmt.Errorf("sshserver: host key required at %s: %w", path, err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("sshserver: create host key dir: %w", err)
		}
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("sshserver: generate host key: %w", err)
		}
		block, err := gossh.MarshalPrivateKey(priv, "midnight-royale-ssh-host")
		if err != nil {
			return nil, fmt.Errorf("sshserver: marshal host key: %w", err)
		}
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			return nil, fmt.Errorf("sshserver: write host key: %w", err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sshserver: read host key: %w", err)
	}
	signer, err := gossh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("sshserver: parse host key: %w", err)
	}
	return signer.PublicKey(), nil
}

// Start binds the TCP listener and starts accepting SSH connections. Call
// Shutdown to stop cleanly.
func Start(cfg Config, assets *ui.Assets, logf func(string, ...any)) (*Server, error) {
	cfg = cfg.WithDefaults()
	profile, err := cfg.Validate()
	if err != nil {
		return nil, err
	}
	if assets == nil {
		return nil, errors.New("sshserver: assets must not be nil")
	}
	if logf == nil {
		logf = log.Printf
	}
	hostPub, err := ensureHostKey(cfg.HostKeyPath, cfg.RequireHostKey)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("sshserver: listen %s: %w", cfg.Listen, err)
	}

	s := &Server{
		cfg:      cfg,
		profile:  profile,
		assets:   assets,
		ln:       ln,
		limiter:  &sessionLimiter{sem: make(chan struct{}, cfg.MaxSessions)},
		hostPub:  hostPub,
		logf:     logf,
		serveErr: make(chan error, 1),
	}

	var uiMiddleware wish.Middleware
	if cfg.Renderer == "legacy" {
		uiMiddleware = bubbletea.MiddlewareWithProgramHandler(s.programHandler())
	} else {
		uiMiddleware = s.directMiddleware()
	}

	middlewares := []wish.Middleware{
		// Innermost: interactive Direct Opt-Go ANSI session (or legacy Bubble Tea fallback).
		uiMiddleware,
		// Guard against non-PTY sessions, command execution, and over-capacity
		// BEFORE allocating any game model or frame buffer.
		s.guardMiddleware(),
	}
	if cfg.RateEvery > 0 && cfg.RateBurst > 0 {
		rl := ratelimiter.NewRateLimiter(rate.Every(cfg.RateEvery), cfg.RateBurst, 10_000)
		middlewares = append(middlewares, ratelimiter.Middleware(rl))
	}

	// Security boundary:
	// - No password or keyboard-interactive auth handlers.
	// - Open anonymous OR public-key access (no accounts, no paywalls, works
	//   even from clients without an ~/.ssh keypair).
	// - No SFTP subsystem, no local/reverse port forwarding, no agent forwarding.
	sshSrv, err := wish.NewServer(
		wish.WithAddress(ln.Addr().String()),
		wish.WithHostKeyPath(cfg.HostKeyPath),
		wish.WithIdleTimeout(cfg.IdleTimeout),
		wish.WithMaxTimeout(cfg.MaxTimeout),
		wish.WithMiddleware(middlewares...),
	)
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("sshserver: create wish server: %w", err)
	}
	// Explicitly ensure port forwarding and subsystems are disabled.
	sshSrv.LocalPortForwardingCallback = nil
	sshSrv.ReversePortForwardingCallback = nil
	sshSrv.SubsystemHandlers = nil

	s.sshSrv = sshSrv
	go func() {
		err := sshSrv.Serve(&noDelayListener{Listener: ln})
		if errors.Is(err, ssh.ErrServerClosed) || errors.Is(err, net.ErrClosed) {
			err = nil
		}
		s.serveErr <- err
	}()
	return s, nil
}

type noDelayListener struct{ net.Listener }

func (l *noDelayListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetNoDelay(true)
	}
	return c, nil
}

// Addr returns the actual bound TCP address (useful when listening on :0).
func (s *Server) Addr() string { return s.ln.Addr().String() }

// HostPublicKey returns the server's SSH host public key for known_hosts pinning.
func (s *Server) HostPublicKey() gossh.PublicKey { return s.hostPub }

// Stats returns a snapshot of session counters.
func (s *Server) Stats() Stats {
	return Stats{
		ActiveSessions:     s.active.Load(),
		TotalSessions:      s.total.Load(),
		RejectedCapacity:   s.rejCap.Load(),
		RejectedNonPTY:     s.rejNonPTY.Load(),
		RejectedCommand:    s.rejCommand.Load(),
		PeakActiveSessions: s.peak.Load(),
	}
}

// Wait blocks until the server exits.
func (s *Server) Wait() error { return <-s.serveErr }

// Shutdown gracefully drains active sessions and closes the listener.
func (s *Server) Shutdown(ctx context.Context) error {
	err := s.sshSrv.Shutdown(ctx)
	if err != nil && !errors.Is(err, ssh.ErrServerClosed) {
		return err
	}
	return nil
}

// guardMiddleware rejects command execution, non-PTY sessions, and over-capacity
// connections BEFORE Bubble Tea or the game allocates any buffers.
func (s *Server) guardMiddleware() wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			if sess.RawCommand() != "" || len(sess.Command()) > 0 {
				s.rejCommand.Add(1)
				fmt.Fprintln(sess.Stderr(), "Midnight Royale: command execution is not permitted; connect interactively (or use ssh <profile-id>@play.0xnorin.app).")
				_ = sess.Exit(1)
				return
			}
			_, _, hasPTY := sess.Pty()
			if !hasPTY {
				s.rejNonPTY.Add(1)
				fmt.Fprintln(sess.Stderr(), "Midnight Royale: an interactive terminal (PTY) is required (use ssh -t).")
				_ = sess.Exit(1)
				return
			}
			if !s.limiter.tryAcquire() {
				s.rejCap.Add(1)
				fmt.Fprintln(sess.Stderr(), "Midnight Royale: server is currently full. Please try again shortly.")
				_ = sess.Exit(1)
				return
			}
			cur := s.active.Add(1)
			s.total.Add(1)
			for {
				p := s.peak.Load()
				if cur <= p || s.peak.CompareAndSwap(p, cur) {
					break
				}
			}
			defer func() {
				s.active.Add(-1)
				s.limiter.release()
			}()
			next(sess)
		}
	}
}

// directMiddleware runs each SSH session with Midnight Royale's zero-alloc
// Direct Opt-Go ANSI renderer + ultraviolet.EventDecoder (1 Write()/frame,
// hardware DECSTBM scroll, and adaptive SSH backpressure).
func (s *Server) directMiddleware() wish.Middleware {
	return func(next ssh.Handler) ssh.Handler {
		return func(sess ssh.Session) {
			var audioSess AudioSession
			if s.cfg.AudioProvider != nil {
				audioSess = s.cfg.AudioProvider.NewSession()
			}
			var profileSess profile.Session
			var profileNotice string
			if s.cfg.ProfileProvider != nil {
				profileSess = s.cfg.ProfileProvider.NewSession(remoteIPFromSession(sess))
				profileNotice = attachSSHUserProfile(sess, profileSess)
			}
			menu := NewMenuModel(s.assets, SessionOptions{
				ASCII:                     s.cfg.ASCII,
				ReducedMotion:             s.cfg.ReducedMotion,
				DeterministicSeed:         s.cfg.DeterministicSeed,
				AllowSeededProfileForTest: s.cfg.AllowSeededProfileForTest,
				Audio:                     audioSess,
				Profile:                   profileSess,
				ProfileNotice:             profileNotice,
				HighScores:                s.cfg.HighScores,
			}, s.cfg.Direct, s.cfg.MaxWidth, s.cfg.MaxHeight)

			defer func() {
				if profileSess != nil {
					_ = profileSess.Close()
				}
				menu.Close()
			}()

			pty, sshWinCh, ok := sess.Pty()
			w, h := 104, 40
			if ok {
				w, h = menu.clampSize(pty.Window.Width, pty.Window.Height)
			}

			winCh := make(chan tea.WindowSizeMsg, 8)
			go func() {
				defer close(winCh)
				for {
					select {
					case <-sess.Context().Done():
						return
					case win, open := <-sshWinCh:
						if !open {
							return
						}
						cw, ch := menu.clampSize(win.Width, win.Height)
						msg := tea.WindowSizeMsg{Width: cw, Height: ch}
						for {
							select {
							case winCh <- msg:
								goto sentResize
							case <-sess.Context().Done():
								return
							default:
								select {
								case <-winCh:
								default:
								}
							}
						}
					sentResize:
					}
				}
			}()

			prog := directterm.NewProgram(
				menu,
				directterm.WithInput(sess),
				directterm.WithOutput(sess),
				directterm.WithContext(sess.Context()),
				directterm.WithWindowSize(w, h),
				directterm.WithWindowSizeCh(winCh),
				directterm.WithIgnoreInputEOF(),
				directterm.WithColorProfile(s.profile),
				directterm.WithFilter(filterSessionMsg(s.cfg.MaxWidth, s.cfg.MaxHeight)),
				directterm.WithBackpressure(func(ev directterm.BackpressureEvent) {
					if ev.Stall || ev.P95Us > 50_000 {
						// Safe: WithBackpressure runs on directterm.Program's single UI goroutine.
						menu.game.StepDownFXProfile()
					}
				}),
			)
			if audioSess != nil {
				audioSess.SetOnPaired(func() {
					go func() {
						select {
						case <-sess.Context().Done():
						default:
							prog.Send(audioPairedMsg{})
						}
					}()
				})
			}
			_, _ = prog.Run()
			next(sess)
		}
	}
}

// programHandler constructs one isolated Bubble Tea program per SSH session.
// Critically, it appends clamped WindowSize, explicit ColorProfile (TrueColor
// by default), and our composed filter AFTER bubbletea.MakeOptions(sess) so
// Wish's emulated-PTY env-based colorprofile detection cannot silently downgrade
// RGB artwork to 256 colors when clients omit COLORTERM.
func (s *Server) programHandler() bubbletea.ProgramHandler {
	return func(sess ssh.Session) *tea.Program {
		var audioSess AudioSession
		if s.cfg.AudioProvider != nil {
			audioSess = s.cfg.AudioProvider.NewSession()
		}
		var profileSess profile.Session
		var profileNotice string
		if s.cfg.ProfileProvider != nil {
			profileSess = s.cfg.ProfileProvider.NewSession(remoteIPFromSession(sess))
			profileNotice = attachSSHUserProfile(sess, profileSess)
		}
		menu := NewMenuModel(s.assets, SessionOptions{
			ASCII:                     s.cfg.ASCII,
			ReducedMotion:             s.cfg.ReducedMotion,
			DeterministicSeed:         s.cfg.DeterministicSeed,
			AllowSeededProfileForTest: s.cfg.AllowSeededProfileForTest,
			Audio:                     audioSess,
			Profile:                   profileSess,
			ProfileNotice:             profileNotice,
			HighScores:                s.cfg.HighScores,
		}, s.cfg.Direct, s.cfg.MaxWidth, s.cfg.MaxHeight)

		// Cancel per-session opponent goroutines, audio pairing, and profile
		// reservations when the SSH session ends (disconnect, timeout, or clean exit).
		// Do not mutate Bubble Tea game model fields from this goroutine.
		go func() {
			<-sess.Context().Done()
			if profileSess != nil {
				_ = profileSess.Close()
			}
			menu.Close()
		}()

		pty, _, ok := sess.Pty()
		w, h := 104, 40
		if ok {
			w, h = menu.clampSize(pty.Window.Width, pty.Window.Height)
		}

		opts := bubbletea.MakeOptions(sess)
		opts = append(opts,
			tea.WithWindowSize(w, h),
			tea.WithColorProfile(s.profile),
			tea.WithFilter(filterSessionMsg(s.cfg.MaxWidth, s.cfg.MaxHeight)),
		)
		prog := tea.NewProgram(menu, opts...)
		if audioSess != nil {
			audioSess.SetOnPaired(func() {
				// Non-blocking notify so browser pairing immediately refreshes
				// the SSH audio screen and enables game sound.
				go func() {
					select {
					case <-sess.Context().Done():
					default:
						prog.Send(audioPairedMsg{})
					}
				}()
			})
		}
		return prog
	}
}

func attachSSHUserProfile(sess ssh.Session, profileSess profile.Session) string {
	if sess == nil || profileSess == nil || !profileSess.Available() {
		return ""
	}
	user := strings.TrimSpace(sess.User())
	norm, _, err := profile.NormalizeCode(user)
	if err != nil {
		// Normal OS usernames (e.g. "claes", "ubuntu", "player") enter Guest mode silently.
		return ""
	}
	ctx, cancel := context.WithTimeout(sess.Context(), 2*time.Second)
	defer cancel()
	ch, err := profileSess.PrepareRestore(ctx, norm)
	if err != nil {
		switch {
		case errors.Is(err, profile.ErrProfileInUse):
			return "Profile is open in another session — playing as Guest."
		case errors.Is(err, profile.ErrRateLimited):
			return "Too many login attempts — playing as Guest."
		default:
			return "Profile ID not recognized — playing as Guest."
		}
	}
	if ch.NeedsMerge {
		_ = profileSess.CancelRestore(ctx, ch.Token)
	}
	return ""
}

func remoteIPFromSession(sess ssh.Session) string {
	if sess == nil || sess.RemoteAddr() == nil {
		return ""
	}
	host, _, err := net.SplitHostPort(sess.RemoteAddr().String())
	if err != nil {
		return sess.RemoteAddr().String()
	}
	return host
}

// Healthcheck dials addr over TCP and verifies an SSH-2.0 server banner is
// returned (preventing false positives from stale loopback proxies or non-SSH
// listeners).
func Healthcheck(addr string) error {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	if conn.LocalAddr().String() == conn.RemoteAddr().String() {
		return fmt.Errorf("sshserver: healthcheck self-connected on closed port %s", addr)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var buf [8]byte
	if _, err := io.ReadFull(conn, buf[:]); err != nil {
		return fmt.Errorf("sshserver: healthcheck banner read: %w", err)
	}
	if !bytes.HasPrefix(buf[:], []byte("SSH-2.0-")) {
		return fmt.Errorf("sshserver: unexpected banner %q", string(buf[:]))
	}
	return nil
}
