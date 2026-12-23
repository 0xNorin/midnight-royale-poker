// Command mraudio is the optional local terminal audio helper for Midnight
// Royale SSH sessions.
//
// It asks permission once before downloading and SHA-256 verifying the ~1.1 MB
// sound pack into the OS user cache directory, stores a minimal local profile,
// pairs with one SSH session using its one-time code, and plays sound effects
// and intro music natively with zero browser required.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"midnight-royale/internal/audio"
	"midnight-royale/internal/buildinfo"
	"midnight-royale/internal/sfx"
	"midnight-royale/internal/sshaudio"
)

// Set with -ldflags -X from the shared Makefile build.
var (
	buildCommit     = "unknown"
	buildTime       = "unknown"
	versionOverride = ""
)

type localProfile struct {
	SchemaVersion    int    `json:"schema_version"`
	DownloadApproved bool   `json:"download_approved"`
	ApprovedAt       string `json:"approved_at,omitempty"`
	LastServer       string `json:"last_server,omitempty"`
	PackVersion      string `json:"pack_version,omitempty"`
	PackHash         string `json:"pack_hash,omitempty"`
}

type runIO struct {
	in         io.Reader
	out        io.Writer
	errOut     io.Writer
	httpClient *http.Client
	makePlayer func(files map[string][]byte, errOut io.Writer) (sfx.Player, func())
	nowFunc    func() time.Time
	defaultDir func() (string, error)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := runWithIO(ctx, os.Args[1:], runIO{
		in:     os.Stdin,
		out:    os.Stdout,
		errOut: os.Stderr,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "mraudio:", err)
		os.Exit(1)
	}
}

func resolveVersion() string {
	if versionOverride != "" {
		return versionOverride
	}
	if buildinfo.Version != "" {
		return buildinfo.Version
	}
	return "2.3.1"
}

func defaultCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		home, herr := os.UserHomeDir()
		if herr != nil || home == "" {
			return "", fmt.Errorf("resolve user cache directory: %w", err)
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, "MidnightRoyale", "ssh-audio"), nil
}

func profilePath(cacheDir string) string {
	return filepath.Join(cacheDir, "profile.json")
}

func loadProfile(cacheDir string) localProfile {
	raw, err := os.ReadFile(profilePath(cacheDir))
	if err != nil {
		return localProfile{SchemaVersion: 1}
	}
	var p localProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		return localProfile{SchemaVersion: 1}
	}
	if p.SchemaVersion == 0 {
		p.SchemaVersion = 1
	}
	return p
}

func saveProfile(cacheDir string, p localProfile) error {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	p.SchemaVersion = 1
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(cacheDir, ".profile-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, profilePath(cacheDir))
}

// splitPairURL extracts an optional #pair=XXXX-XXXX fragment if the user pasted
// the browser link directly into mraudio.
func splitPairURL(rawURL string) (cleanURL, fragmentCode string) {
	rawURL = strings.TrimSpace(rawURL)
	if base, frag, ok := strings.Cut(rawURL, "#"); ok {
		cleanURL = strings.TrimSpace(base)
		if code, ok := strings.CutPrefix(strings.TrimSpace(frag), "pair="); ok {
			fragmentCode = strings.TrimSpace(code)
		}
		return cleanURL, fragmentCode
	}
	return rawURL, ""
}

func fmtBytes(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2f MB", float64(n)/1_000_000)
	case n >= 1_000:
		return fmt.Sprintf("%.1f kB", float64(n)/1_000)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

type playerSink struct {
	player sfx.Player
	out    io.Writer
	quiet  bool
}

func (s *playerSink) OnEvent(ev sshaudio.Event, _ time.Duration) {
	if s.player == nil {
		return
	}
	switch ev.Type {
	case "play":
		s.player.Play(ev.ID)
	case "stop":
		s.player.Stop(ev.ID)
	case "music_play":
		s.player.PlayMusic()
	case "music_fade":
		dur := time.Duration(ev.FadeMS) * time.Millisecond
		if dur <= 0 {
			dur = 3500 * time.Millisecond
		}
		s.player.FadeMusic(dur)
	case "music_stop":
		s.player.StopMusic()
	case "mute":
		s.player.SetEnabled(false)
	case "sync":
		s.player.SetEnabled(ev.Enabled)
		if ev.Enabled && ev.MusicActive {
			s.player.PlayMusic()
		} else {
			s.player.StopMusic()
		}
	case "revoke":
		s.player.SetEnabled(false)
		s.player.StopMusic()
	}
}

func runWithIO(ctx context.Context, args []string, ioCfg runIO) error {
	if ioCfg.in == nil {
		ioCfg.in = strings.NewReader("")
	}
	if ioCfg.out == nil {
		ioCfg.out = io.Discard
	}
	if ioCfg.errOut == nil {
		ioCfg.errOut = io.Discard
	}
	if ioCfg.nowFunc == nil {
		ioCfg.nowFunc = time.Now
	}
	if ioCfg.defaultDir == nil {
		ioCfg.defaultDir = defaultCacheDir
	}

	fs := flag.NewFlagSet("mraudio", flag.ContinueOnError)
	fs.SetOutput(ioCfg.errOut)
	var (
		urlFlag    = fs.String("url", "", "SSH audio bridge URL (e.g. http://127.0.0.1:22223/)")
		codeFlag   = fs.String("code", "", "one-time pair code shown in SSH (e.g. ABCD-EFGH)")
		cacheDir   = fs.String("cache-dir", "", "override local audio cache/profile directory")
		autoYes    = fs.Bool("yes", false, "approve first-time sound pack download without prompting")
		silent     = fs.Bool("silent", false, "verify cache and events without opening local speakers")
		showStatus = fs.Bool("status", false, "show local profile and sound cache status, then exit")
		clearCache = fs.Bool("clear-cache", false, "delete cached sound pack and local profile, then exit")
		showVer    = fs.Bool("version", false, "print version and exit")
	)
	fs.Usage = func() {
		fmt.Fprintf(ioCfg.errOut, "Midnight Royale SSH Audio Helper %s\n\n", resolveVersion())
		fmt.Fprintln(ioCfg.errOut, "Usage:")
		fmt.Fprintln(ioCfg.errOut, "  mraudio <audio-url> <pair-code>")
		fmt.Fprintln(ioCfg.errOut, "  mraudio <pair-code>              (reuses saved server URL)")
		fmt.Fprintln(ioCfg.errOut, "  mraudio -status | -clear-cache")
		fmt.Fprintln(ioCfg.errOut, "\nFlags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVer {
		fmt.Fprintf(ioCfg.out, "Midnight Royale SSH Audio Helper %s\n", resolveVersion())
		return nil
	}

	dir := strings.TrimSpace(*cacheDir)
	if dir == "" {
		var err error
		dir, err = ioCfg.defaultDir()
		if err != nil {
			return err
		}
	}

	if *clearCache {
		if err := os.RemoveAll(dir); err != nil {
			return fmt.Errorf("clear cache: %w", err)
		}
		fmt.Fprintf(ioCfg.out, "Cleared local audio cache: %s\n", dir)
		return nil
	}

	prof := loadProfile(dir)
	if *showStatus {
		return printStatus(ioCfg.out, dir, prof)
	}

	baseURL := strings.TrimSpace(*urlFlag)
	pairCode := strings.TrimSpace(*codeFlag)

	// Parse ergonomic positional arguments:
	//   mraudio <url> <code>
	//   mraudio <url>#pair=<code>
	//   mraudio <code>   (reusing saved profile.LastServer)
	pos := fs.Args()
	for _, p := range pos {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
			u, fc := splitPairURL(p)
			if baseURL == "" {
				baseURL = u
			}
			if pairCode == "" && fc != "" {
				pairCode = fc
			}
		} else if pairCode == "" {
			pairCode = p
		}
	}
	if baseURL != "" {
		u, fc := splitPairURL(baseURL)
		baseURL = u
		if pairCode == "" && fc != "" {
			pairCode = fc
		}
	}
	if baseURL == "" && prof.LastServer != "" {
		baseURL = prof.LastServer
	}
	if baseURL == "" {
		fs.Usage()
		return errors.New("missing audio URL (example: mraudio http://127.0.0.1:22223/ ABCD-EFGH)")
	}

	reader := bufio.NewReader(ioCfg.in)
	if pairCode == "" {
		fmt.Fprint(ioCfg.out, "One-time pair code from SSH: ")
		line, err := reader.ReadString('\n')
		if err != nil && len(strings.TrimSpace(line)) == 0 {
			return errors.New("missing pairing code")
		}
		pairCode = strings.TrimSpace(line)
	}
	if pairCode == "" {
		return errors.New("missing pairing code")
	}

	recv := &sshaudio.Receiver{
		BaseURL:  baseURL,
		CacheDir: dir,
		HTTP:     ioCfg.httpClient,
	}

	manifest, err := recv.FetchManifest(ctx)
	if err != nil {
		return fmt.Errorf("reach audio server %s: %w", baseURL, err)
	}

	// Ask explicit one-time permission before writing sound files into the local
	// user cache directory (unless already approved in profile.json or -yes).
	if !prof.DownloadApproved && !*autoYes {
		fmt.Fprintf(ioCfg.out, "Midnight Royale SSH Audio Helper\n")
		fmt.Fprintf(ioCfg.out, "Sound pack: %s (%s, SHA-256 verified)\n", fmtBytes(manifest.TotalBytes), manifest.CodecSummary)
		fmt.Fprintf(ioCfg.out, "Cache dir:  %s\n", dir)
		fmt.Fprint(ioCfg.out, "Download and cache sound files here? [Y/n]: ")
		ans, _ := reader.ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "" && ans != "y" && ans != "yes" {
			fmt.Fprintln(ioCfg.out, "Cancelled — no audio files downloaded.")
			return nil
		}
		prof.DownloadApproved = true
		prof.ApprovedAt = ioCfg.nowFunc().UTC().Format(time.RFC3339)
		if err := saveProfile(dir, prof); err != nil {
			return fmt.Errorf("save profile: %w", err)
		}
	} else if !prof.DownloadApproved && *autoYes {
		prof.DownloadApproved = true
		prof.ApprovedAt = ioCfg.nowFunc().UTC().Format(time.RFC3339)
		if err := saveProfile(dir, prof); err != nil {
			return fmt.Errorf("save profile: %w", err)
		}
	}

	syncRes, err := recv.SyncPack(ctx, true)
	if err != nil {
		return fmt.Errorf("sync sound pack: %w", err)
	}
	prof.LastServer = baseURL
	prof.PackVersion = syncRes.Manifest.Version
	prof.PackHash = syncRes.Manifest.PackHash
	if err := saveProfile(dir, prof); err != nil {
		return fmt.Errorf("update profile: %w", err)
	}

	if syncRes.TotalFetched == 0 {
		fmt.Fprintf(ioCfg.out, "Using local cache (0 B downloaded, %d tracks verified): %s\n", syncRes.CacheHits, dir)
	} else {
		fmt.Fprintf(ioCfg.out, "Cached %s (%d tracks verified) -> %s\n",
			fmtBytes(syncRes.TotalFetched), len(syncRes.Manifest.SFX)+len(syncRes.Manifest.Music), dir)
	}

	tracks, _, err := recv.LoadCachedTracks()
	if err != nil {
		return fmt.Errorf("load cached tracks: %w", err)
	}

	var player sfx.Player
	var cleanup func()
	if ioCfg.makePlayer != nil {
		player, cleanup = ioCfg.makePlayer(tracks, ioCfg.errOut)
	} else if !*silent {
		eng := audio.NewFromMap(tracks, func(format string, a ...any) {
			fmt.Fprintf(ioCfg.errOut, format+"\n", a...)
		})
		eng.PredecodeSFX()
		eng.WaitReady(2 * time.Second)
		if err := eng.Err(); err != nil {
			fmt.Fprintf(ioCfg.errOut, "mraudio: speaker unavailable (%v); staying connected silently\n", err)
		}
		player = eng
		cleanup = eng.StopAll
	}
	if cleanup != nil {
		defer cleanup()
	}

	sink := &playerSink{player: player, out: ioCfg.out}
	recv.Sink = sink

	initialState, err := recv.Pair(ctx, pairCode)
	if err != nil {
		return fmt.Errorf("pair failed: %w", err)
	}
	sink.OnEvent(initialState, 0)
	fmt.Fprintln(ioCfg.out, "Connected to SSH session. Local audio active (Ctrl+C to disconnect).")

	err = recv.StreamEvents(ctx)
	if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
		return fmt.Errorf("audio stream ended: %w", err)
	}
	fmt.Fprintln(ioCfg.out, "SSH session ended — local audio disconnected.")
	return nil
}

func printStatus(out io.Writer, dir string, prof localProfile) error {
	fmt.Fprintf(out, "Cache dir:  %s\n", dir)
	fmt.Fprintf(out, "Approved:   %v\n", prof.DownloadApproved)
	if prof.LastServer != "" {
		fmt.Fprintf(out, "Server:     %s\n", prof.LastServer)
	}
	recv := &sshaudio.Receiver{CacheDir: dir}
	tracks, m, err := recv.LoadCachedTracks()
	if err != nil {
		fmt.Fprintln(out, "Sound pack: not cached")
		return nil
	}
	fmt.Fprintf(out, "Sound pack: v%s (%d tracks, %s verified)\n", m.Version, len(tracks), fmtBytes(m.TotalBytes))
	return nil
}
