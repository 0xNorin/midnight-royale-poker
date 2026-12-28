// Command mrssh serves the current Midnight Royale game over SSH using Wish.
//
// It shares the exact same game rules, opponents, progression, UI, and embedded
// artwork as the offline desktop client, while keeping zero local audio device
// dependencies and zero embedded Ogg sound files in the server binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"midnight-royale/assets"
	"midnight-royale/internal/buildinfo"
	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/profileapi"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/sshaudio"
	"midnight-royale/internal/sshserver"
	"midnight-royale/internal/ui"
)

// Set with -ldflags -X from the shared Makefile build.
var (
	buildCommit     = "unknown"
	buildTime       = "unknown"
	versionOverride = ""
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "mrssh:", err)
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
	if raw, err := os.ReadFile("VERSION"); err == nil {
		if v := strings.TrimSpace(string(raw)); v != "" {
			return v
		}
	}
	return "3.1.1"
}

func run(args []string) error {
	fs := flag.NewFlagSet("mrssh", flag.ContinueOnError)
	cfg := sshserver.Config{}.WithDefaults()
	fs.StringVar(&cfg.Listen, "listen", sshserver.DefaultListen, "TCP listen address (loopback recommended for local testing)")
	fs.StringVar(&cfg.HostKeyPath, "host-key", sshserver.DefaultHostKeyPath, "path to Ed25519 SSH host key")
	fs.BoolVar(&cfg.RequireHostKey, "require-host-key", false, "fail startup if host key file does not exist")
	fs.IntVar(&cfg.MaxSessions, "max-sessions", sshserver.DefaultMaxSessions, "maximum concurrent SSH sessions")
	fs.DurationVar(&cfg.IdleTimeout, "idle-timeout", sshserver.DefaultIdleTimeout, "per-session idle timeout")
	fs.DurationVar(&cfg.MaxTimeout, "max-timeout", sshserver.DefaultMaxTimeout, "per-session absolute timeout")
	fs.DurationVar(&cfg.RateEvery, "rate-every", sshserver.DefaultRateEvery, "minimum interval between new connections per IP (0 disables)")
	fs.IntVar(&cfg.RateBurst, "rate-burst", sshserver.DefaultRateBurst, "burst size per IP for rate limiting")
	fs.IntVar(&cfg.MaxWidth, "max-width", sshserver.DefaultMaxWidth, "maximum clamped terminal width")
	fs.IntVar(&cfg.MaxHeight, "max-height", sshserver.DefaultMaxHeight, "maximum clamped terminal height")
	fs.StringVar(&cfg.Colors, "colors", "truecolor", "terminal color profile: truecolor, 256, 16")
	fs.StringVar(&cfg.Renderer, "renderer", "direct", "terminal renderer: direct (Opt-Go ANSI) or legacy (Bubble Tea)")
	fs.BoolVar(&cfg.ASCII, "ascii", false, "ASCII UI symbols and card suits; artwork stays Unicode")
	fs.BoolVar(&cfg.ReducedMotion, "reduced-motion", false, "immediate drawer reveal")
	fs.BoolVar(&cfg.Direct, "direct", false, "skip SSH lobby menu and enter Midnight Royale directly")
	audioListen := fs.String("audio-listen", "", "optional loopback HTTP/SSE address for local browser audio (e.g. 127.0.0.1:22223)")
	profileAPIListen := fs.String("profile-api-listen", "", "optional loopback HTTP address for desktop profile sync & read-only high scores (e.g. 127.0.0.1:22224)")
	highscoreCORS := fs.String("highscore-cors-origin", "", "optional Access-Control-Allow-Origin for GET /api/highscores (default https://0xnorin.app)")
	audioPublicURL := fs.String("audio-public-url", "", "optional clean public URL shown to SSH players when behind HTTPS proxy")
	_ = fs.String("helper-url", "", "deprecated: ignored (SSH audio is browser-only)")
	soundPackDir := fs.String("sound-pack-dir", "bin/sound-pack", "directory containing the built sound pack when -audio-listen is set")
	ver := fs.Bool("version", false, "print the version and exit")
	showBuildInfo := fs.Bool("build-info", false, "print build identity as JSON and exit")
	validateAssets := fs.Bool("validate-assets", false, "validate embedded art pack and exit")
	healthcheck := fs.Bool("healthcheck", false, "dial -listen and exit 0 if reachable")
	initProfileDB := fs.Bool("init-profile-db", false, "explicitly initialize/migrate the SQLite profile database at MR_PROFILE_DB and exit")
	backupProfileDB := fs.String("backup-profile-db", "", "write a verified online SQLite backup of MR_PROFILE_DB to this path and exit")
	replayDeletions := fs.Bool("replay-profile-deletions", false, "replay MR_PROFILE_DELETION_LOG and inactivity expiry onto MR_PROFILE_DB and verify integrity")
	purgeExpired := fs.Bool("purge-expired-profiles", false, "run one bounded inactivity expiry purge against MR_PROFILE_DB and exit")
	purgeDryRun := fs.Bool("purge-dry-run", true, "report eligible expired profiles without deleting when -purge-expired-profiles is set")
	if err := fs.Parse(args); err != nil {
		return err
	}

	ui.Version = resolveVersion()
	if *ver {
		fmt.Println("Midnight Royale SSH", ui.Version)
		return nil
	}
	if *showBuildInfo {
		commit := buildCommit
		if commit == "unknown" && buildinfo.Commit != "unknown" {
			commit = buildinfo.Commit
		}
		built := buildTime
		if built == "unknown" && buildinfo.Built != "unknown" {
			built = buildinfo.Built
		}
		return buildinfo.WriteJSON(os.Stdout, "mrssh", ui.Version, commit, built, assets.Art)
	}
	if *healthcheck {
		return sshserver.Healthcheck(cfg.Listen)
	}

	profileDBPath := strings.TrimSpace(os.Getenv("MR_PROFILE_DB"))
	profileDelLog := strings.TrimSpace(os.Getenv("MR_PROFILE_DELETION_LOG"))
	if profileDBPath != "" && profileDelLog == "" {
		profileDelLog = profileDBPath + ".deletions.log"
	}
	retentionDays := profile.DefaultRetentionDays
	if raw := strings.TrimSpace(os.Getenv("MR_PROFILE_RETENTION_DAYS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			retentionDays = n
		}
	}

	if *initProfileDB {
		if profileDBPath == "" {
			return fmt.Errorf("MR_PROFILE_DB must be set when using -init-profile-db")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := profilesqlite.InitDB(ctx, profilesqlite.Config{
			Path:            profileDBPath,
			DeletionLogPath: profileDelLog,
			Catalog:         ui.ProfileCatalog(),
			RetentionDays:   retentionDays,
		}); err != nil {
			return err
		}
		fmt.Printf("Initialized profile database at %s (schema v%d).\n", profileDBPath, profilesqlite.CurrentSchemaVersion)
		return nil
	}
	if *backupProfileDB != "" {
		if profileDBPath == "" {
			return fmt.Errorf("MR_PROFILE_DB must be set when using -backup-profile-db")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := profilesqlite.OnlineBackup(ctx, profileDBPath, *backupProfileDB); err != nil {
			return err
		}
		fmt.Printf("Verified online backup written to %s.\n", *backupProfileDB)
		return nil
	}
	if *replayDeletions {
		if profileDBPath == "" {
			return fmt.Errorf("MR_PROFILE_DB must be set when using -replay-profile-deletions")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		deleted, err := profilesqlite.ReplayDeletionsAndExpiry(ctx, profileDBPath, profileDelLog, time.Now().UTC(), retentionDays)
		if err != nil {
			return err
		}
		if err := profilesqlite.VerifyDatabase(ctx, profileDBPath); err != nil {
			return err
		}
		fmt.Printf("Replayed deletions/expiry and verified %s (removed=%d).\n", profileDBPath, deleted)
		return nil
	}
	if *purgeExpired {
		if profileDBPath == "" {
			return fmt.Errorf("MR_PROFILE_DB must be set when using -purge-expired-profiles")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		st, err := profilesqlite.Open(ctx, profilesqlite.Config{
			Path:            profileDBPath,
			DeletionLogPath: profileDelLog,
			Catalog:         ui.ProfileCatalog(),
			RetentionDays:   retentionDays,
			AllowCreate:     false,
		})
		if err != nil {
			return err
		}
		defer st.Close()
		rep, err := st.PurgeExpired(ctx, profilesqlite.PurgeOptions{DryRun: *purgeDryRun})
		if err != nil {
			return err
		}
		fmt.Printf("Purge complete (dry_run=%v cutoff=%d eligible=%d deleted=%d skipped=%d).\n",
			rep.DryRun, rep.CutoffUnix, rep.Eligible, rep.Deleted, rep.Skipped)
		return nil
	}

	a, err := ui.LoadAssets(assets.Art)
	if err != nil {
		return err
	}
	if err := a.LoadPoses(assets.Poses); err != nil {
		return err
	}
	if err := a.LoadCheckIn(assets.CheckIn); err != nil {
		return err
	}
	if *validateAssets {
		if err := a.Validate(); err != nil {
			return err
		}
		fmt.Printf("Verified %d scenes, %d faces, %d collections and the intro.\n", len(a.Art), len(a.Faces), len(a.Collections))
		return nil
	}

	var profileStore *profilesqlite.Store
	var profileAPI *profileapi.Server
	if profileDBPath != "" {
		openCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		st, openErr := profilesqlite.Open(openCtx, profilesqlite.Config{
			Path:            profileDBPath,
			DeletionLogPath: profileDelLog,
			Catalog:         ui.ProfileCatalog(),
			RetentionDays:   retentionDays,
			AllowCreate:     false, // fail closed on missing pre-initialized DB
			Alarmf:          log.Printf,
		})
		cancel()
		if openErr != nil {
			log.Printf("mrssh ALERT: profile database unavailable (%v); continuing in guest-only mode", openErr)
			cfg.ProfileProvider = profile.NewUnavailableProvider(retentionDays)
		} else {
			profileStore = st
			cfg.ProfileProvider = st
			cfg.HighScores = newSQLiteHighScoresAdapter(st)
			log.Printf("mrssh player profiles enabled (schema=v%d retention=%dd)", profilesqlite.CurrentSchemaVersion, retentionDays)

			apiAddr := strings.TrimSpace(*profileAPIListen)
			if apiAddr == "" {
				apiAddr = strings.TrimSpace(os.Getenv("MR_PROFILE_API_LISTEN"))
			}
			corsOrigin := strings.TrimSpace(*highscoreCORS)
			if corsOrigin == "" {
				corsOrigin = strings.TrimSpace(os.Getenv("MR_HIGHSCORE_CORS_ORIGIN"))
			}
			if apiAddr != "" {
				apiSrv, apiErr := profileapi.Start(profileStore, profileapi.Options{
					Listen:     apiAddr,
					CORSOrigin: corsOrigin,
					Logf:       log.Printf,
				})
				if apiErr != nil {
					_ = profileStore.Close()
					return apiErr
				}
				profileAPI = apiSrv
				log.Printf("mrssh profile & highscores HTTP API listening on %s", profileAPI.Addr())
			}
		}
	}

	var audioBridge *sshaudio.Bridge
	if *audioListen != "" {
		audioBridge, err = sshaudio.StartBridgeWithOptions(*audioListen, *soundPackDir, sshaudio.BridgeOptions{
			PublicURL: *audioPublicURL,
		})
		if err != nil {
			return err
		}
		cfg.AudioProvider = audioBridge
		log.Printf("mrssh optional local audio bridge listening on %s (pack v%s)", audioBridge.BaseURL(), audioBridge.Manifest().Version)
	}

	srv, err := sshserver.Start(cfg, a, log.Printf)
	if err != nil {
		if audioBridge != nil {
			_ = audioBridge.Shutdown(context.Background())
		}
		if profileAPI != nil {
			_ = profileAPI.Shutdown(context.Background())
		}
		if profileStore != nil {
			_ = profileStore.Close()
		}
		return err
	}
	log.Printf("mrssh %s listening on %s (colors=%s max-sessions=%d)", ui.Version, srv.Addr(), cfg.Colors, cfg.MaxSessions)

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-sigCh:
		log.Printf("mrssh received %s, shutting down...", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if audioBridge != nil {
			_ = audioBridge.Shutdown(ctx)
		}
		if profileAPI != nil {
			_ = profileAPI.Shutdown(ctx)
		}
		shutdownErr := srv.Shutdown(ctx)
		if profileStore != nil {
			_ = profileStore.Close()
		}
		return shutdownErr
	case err := <-waitCh(srv):
		if audioBridge != nil {
			_ = audioBridge.Shutdown(context.Background())
		}
		if profileAPI != nil {
			_ = profileAPI.Shutdown(context.Background())
		}
		if profileStore != nil {
			_ = profileStore.Close()
		}
		return err
	}
}

func waitCh(srv *sshserver.Server) <-chan error {
	ch := make(chan error, 1)
	go func() { ch <- srv.Wait() }()
	return ch
}

type sqliteHighScoresAdapter struct {
	store *profilesqlite.Store
	mu    sync.Mutex
	until time.Time
	data  ui.HighScoresResponse
}

func newSQLiteHighScoresAdapter(store *profilesqlite.Store) *sqliteHighScoresAdapter {
	return &sqliteHighScoresAdapter{store: store}
}

func (a *sqliteHighScoresAdapter) FetchHighScores(ctx context.Context) (ui.HighScoresResponse, error) {
	a.mu.Lock()
	if !a.until.IsZero() && time.Now().Before(a.until) {
		cached := a.data
		a.mu.Unlock()
		return cached, nil
	}
	a.mu.Unlock()

	cols, err := a.store.QueryPublicLeaderboards(ctx, progress.RoyalScoreVersion, 10)
	if err != nil {
		return ui.HighScoresResponse{}, err
	}
	out := ui.HighScoresResponse{
		GeneratedAtUnix: time.Now().UTC().Unix(),
		ScoreVersion:    progress.RoyalScoreVersion,
		Collections:     make(map[ui.CollectionID]ui.CollectionHighScores, len(cols)),
	}
	for _, col := range cols {
		id := ui.CollectionID(col.ID)
		entries := make([]ui.HighScoreEntry, 0, min(len(col.Entries), 10))
		for i, e := range col.Entries {
			if i >= 10 {
				break
			}
			nick := profile.SanitizeNicknameForRender(e.Nickname)
			if nick == "" {
				nick = "PLAYER"
			}
			entries = append(entries, ui.HighScoreEntry{
				Rank:     e.Rank,
				Nickname: nick,
				Total:    e.Total,
			})
		}
		out.Collections[id] = ui.CollectionHighScores{
			ID:         id,
			Name:       col.Name,
			RosterSize: col.RosterSize,
			MaxScore:   col.MaxScore,
			Entries:    entries,
		}
	}

	a.mu.Lock()
	a.data = out
	a.until = time.Now().Add(10 * time.Second)
	a.mu.Unlock()
	return out, nil
}
