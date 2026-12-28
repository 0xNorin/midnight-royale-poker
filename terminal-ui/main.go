// Midnight Royale is a local five-card draw game.
package main

import (
	"context"
	_ "embed"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"midnight-royale/assets"
	"midnight-royale/assets/sound"
	"midnight-royale/internal/adultcontent"
	"midnight-royale/internal/appdata"
	"midnight-royale/internal/audio"
	"midnight-royale/internal/buildinfo"
	"midnight-royale/internal/logging"
	"midnight-royale/internal/profile"
	"midnight-royale/internal/profile/remote"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

// diag is the optional client diagnostics logger. main()'s panic handler uses it
// too.
var diag *logging.Logger

// Set with -ldflags -X. versionOverride replaces the VERSION file's value.
var (
	buildCommit     = "unknown"
	buildTime       = "unknown"
	versionOverride = ""
)

//go:embed VERSION
var embeddedVersion string

func main() {
	defer func() {
		if r := recover(); r != nil {
			stack := debug.Stack()
			fmt.Fprintf(os.Stderr, "panic: %v\n%s\n", r, stack)
			if diag != nil {
				diag.Errorf("panic: %v\n%s", r, stack)
			}
			os.Exit(2)
		}
	}()
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, "Midnight Royale:", e)
		if diag != nil {
			diag.Errorf("%v", e)
		}
		os.Exit(1)
	}
}

func validate(c ui.Config) error {
	if !slices.Contains(append(ui.ScreenOrder, "help", "pause"), c.Screen) {
		return fmt.Errorf("unknown screen %q", c.Screen)
	}
	if !slices.Contains(ui.PhaseOrder, c.Phase) {
		return fmt.Errorf("unknown phase %q", c.Phase)
	}
	if c.Stage < 1 || c.Stage > 5 {
		return fmt.Errorf("stage must be 1..5")
	}
	found := false
	for _, ch := range ui.ShippedCharacters() {
		if ch.ID == c.Character {
			found = true
		}
	}
	if !found {
		return fmt.Errorf("unknown character %q", c.Character)
	}
	if c.Collection != "" {
		foundCollection := false
		for _, col := range ui.Collections() {
			if col.ID == ui.CollectionID(c.Collection) {
				foundCollection = true
			}
		}
		if !foundCollection {
			return fmt.Errorf("unknown collection %q", c.Collection)
		}
	}
	return nil
}

func run() error {
	var c ui.Config
	flag.StringVar(&c.Screen, "screen", "opening", "opening, collection, select, intro, game, gallery, settings, help, pause")
	flag.StringVar(&c.Character, "character", "amy", "character ID (lowercase)")
	flag.StringVar(&c.Collection, "collection", "", "collection ID for the collection selector (default: grand-riviera-hotel)")
	flag.StringVar(&c.Phase, "phase", "new", "new, hold, bet, opponent, win, loss, tie, match, victory")
	flag.IntVar(&c.Stage, "stage", 1, "approved image stage 1..5")
	flag.BoolVar(&c.ReducedMotion, "reduced-motion", false, "immediate drawer opening/closing")
	flag.BoolVar(&c.ASCII, "ascii", false, "ASCII UI symbols and card suits; artwork remains Unicode")
	flag.BoolVar(&c.Dev, "dev", false, "show fixture shortcuts")
	flag.BoolVar(&c.Demo, "fixture-demo", false, "development-only visual fixture mode (not real poker)")
	flag.Int64Var(&c.DeterministicSeed, "demo-seed", 0, "deterministic real-game seed for tests/VHS only")
	flag.BoolVar(&c.DisableSave, "no-save", false, "disable local progress writes for tests/demos")
	flag.StringVar(&c.SavePath, "save-path", "", "override the local save path")
	offline := flag.Bool("offline", false, "disable all online profile sync and online high score requests (also MR_OFFLINE=1)")
	profileURL := flag.String("profile-url", "", "override optional online profile & high scores server URL (default https://play.0xnorin.app)")
	profileID := flag.String("profile", "", "connect to an online Profile ID on launch")
	check := flag.Bool("validate-assets", false, "validate embedded art and exit without entering terminal")
	ver := flag.Bool("version", false, "print the version")
	debugLog := flag.Bool("debug-log", false, "log UI/state transitions and content stages to the app log")
	dump := flag.String("dump", "", "write a diagnostic ANSI frame (not a terminal screenshot)")
	printSavePath := flag.Bool("print-save-path", false, "print the OS-specific local save path and exit")
	width := flag.Int("width", 104, "diagnostic dump width only")
	height := flag.Int("height", 40, "diagnostic dump height only")
	scroll := flag.Int("scroll", 0, "initial portrait row offset")
	closed := flag.Bool("drawer-closed", false, "start gameplay with drawer closed for visual comparison")
	buildInfo := flag.Bool("build-info", false, "print build identity as JSON and exit")
	colors := flag.String("colors", "truecolor", "terminal palette: truecolor, 256, 16")
	renderer := flag.String("renderer", "direct", "terminal renderer: direct (Opt-Go ANSI) or legacy (Bubble Tea)")
	flag.Parse()
	switch *renderer {
	case "direct", "legacy":
	default:
		return fmt.Errorf("unknown renderer %q (want direct, legacy)", *renderer)
	}
	termProfile := colorprofile.TrueColor
	switch *colors {
	case "truecolor":
	case "256":
		termProfile = colorprofile.ANSI256
	case "16":
		termProfile = colorprofile.ANSI
	default:
		return fmt.Errorf("unknown terminal palette %q", *colors)
	}
	ui.Version = strings.TrimSpace(embeddedVersion)
	if buildinfo.Version != "" {
		ui.Version = buildinfo.Version
	}
	if versionOverride != "" {
		ui.Version = versionOverride
	}
	if *ver {
		fmt.Println("Midnight Royale", ui.Version)
		return nil
	}
	if *buildInfo {
		return printBuildInfo()
	}
	if *printSavePath {
		path, err := progress.DefaultPath()
		if err != nil {
			return err
		}
		fmt.Println(path)
		return nil
	}
	if e := validate(c); e != nil {
		return e
	}
	a, e := ui.LoadAssets(assets.Art)
	if e != nil {
		return e
	}
	if e = a.LoadPoses(assets.Poses); e != nil {
		return e
	}
	if e = a.LoadCheckIn(assets.CheckIn); e != nil {
		return e
	}
	dataNamespace := appdata.Production
	if c.Dev || c.Demo {
		dataNamespace = appdata.Development
	}
	c.AdultContent = adultcontent.NewDefaultStore(dataNamespace)

	dataRoot, err := appdata.Dir(dataNamespace)
	if err != nil {
		return err
	}
	diag, err = logging.Open(filepath.Join(dataRoot, "logs"), "app.log")
	if err != nil {
		return err
	}
	diag.SetDebug(*debugLog)
	defer diag.Close()
	diag.Printf("startup version=%s namespace=%s data=%s", ui.Version, dataNamespace, dataRoot)
	diag.Printf("assets %d scenes %d faces", len(a.Art), len(a.Faces))
	if *check {
		if e = a.Validate(); e != nil {
			return e
		}
		fmt.Printf("Verified %d scenes, %d faces, %d collections and the intro.\n", len(a.Art), len(a.Faces), len(a.Collections))
		return nil
	}
	if *dump != "" {
		return writeDump(*dump, a, c, *width, *height, *scroll, *closed)
	}
	var remoteProf *remote.Session
	var sendFn atomic.Value
	var exiting atomic.Bool
	offlineMode := *offline || os.Getenv("MR_OFFLINE") != ""
	srvURL := strings.TrimSpace(*profileURL)
	if srvURL == "" {
		srvURL = strings.TrimSpace(os.Getenv("MR_PROFILE_URL"))
	}
	if srvURL == "" {
		srvURL = remote.DefaultServerURL
	}
	if offlineMode {
		c.HighScoresOffline = true
	} else if !c.Dev && !c.Demo {
		c.HighScores = ui.NewHTTPHighScoresFetcher(srvURL, nil)
	}
	enableDesktopProfile := !c.DisableSave && !c.Dev && !c.Demo && c.SavePath == ""
	if enableDesktopProfile {
		remoteProf = remote.NewSession(remote.Config{
			ServerURL:     srvURL,
			DataDir:       dataRoot,
			OfflineLocked: offlineMode,
			OnSync: func(epoch uint64, snap profile.Snapshot) {
				if !exiting.Load() {
					if fn, ok := sendFn.Load().(func(tea.Msg)); ok && fn != nil {
						fn(ui.ProfileSyncedMsg{Epoch: epoch, Snapshot: snap})
					}
				}
			},
		})
		c.Profile = remoteProf
		if !offlineMode {
			// Start explicitly remembered sync only after the player clears
			// the opening screen and 18+ / future Check-in startup flow.
			c.OnStartupReady = func() {
				if !exiting.Load() && remoteProf != nil {
					remoteProf.StartAutoSync(context.Background())
				}
			}
		}
	}

	var cliProfileSnap *profile.Snapshot
	if strings.TrimSpace(*profileID) != "" {
		norm, _, err := profile.NormalizeCode(*profileID)
		if err != nil {
			return fmt.Errorf("invalid --profile ID (expected %d chars a-z/0-9 without i/l/o/u)", profile.CodeSymbols)
		}
		if remoteProf != nil && !offlineMode {
			lctx, lcancel := context.WithTimeout(context.Background(), 3*time.Second)
			snap, lerr := remoteProf.LinkExistingDesktop(lctx, norm, true, false)
			lcancel()
			if lerr == nil {
				cliProfileSnap = &snap
			} else {
				diag.Printf("profile --profile link skipped: %v", lerr)
			}
		}
	}

	m := ui.New(c, a)
	if cliProfileSnap != nil {
		m.MergeProfileSnapshot(*cliProfileSnap)
	}
	m.Scroll = max(0, min(72-(*height-4), *scroll))
	if *closed {
		m.DrawerOpen = false
		m.Reveal = 0
		m.Focus = "art"
	}
	eng := audio.NewWithAmbience(sound.Files, sound.Ambience, diag.Errorf)
	m.Audio = eng
	eng.SetEnabled(m.SoundEffects)

	// Stop audio cleanly if the terminal window is closed (SIGHUP). Bubble Tea
	// only handles SIGINT/SIGTERM; without this the looping theme can keep
	// playing through the WSLg audio bridge after the window is gone.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGHUP)
	go func() {
		<-sig
		eng.StopAll()
		if remoteProf != nil {
			_ = remoteProf.Close()
		}
		os.Exit(0)
	}()

	if diag.DebugEnabled() {
		ui.Logf = diag.Debugf
	}
	diag.Printf("ui: starting (renderer=%s)", *renderer)
	onReady := func(send func(tea.Msg)) { sendFn.Store(send) }
	if *renderer == "legacy" {
		prog := tea.NewProgram(m, tea.WithColorProfile(termProfile), tea.WithFilter(ui.FilterUnchangedHover))
		onReady(prog.Send)
		_, e = prog.Run()
	} else {
		e = runDesktopDirect(m, termProfile, onReady)
	}
	exiting.Store(true)
	eng.StopAll()
	if remoteProf != nil {
		_ = remoteProf.Close()
	}
	if e != nil {
		diag.Errorf("ui: %v", e)
		return e
	}
	diag.Printf("clean shutdown")
	return nil
}

// writeDump renders one frame to a file without a terminal.
func writeDump(path string, assets *ui.Assets, c ui.Config, width, height, scroll int, closed bool) error {
	if width < 1 || width > 400 || height < 1 || height > 200 {
		return fmt.Errorf("diagnostic dimensions out of range")
	}
	m := ui.New(c, assets)
	m.Scroll = max(0, min(72-(height-4), scroll))
	if closed {
		m.DrawerOpen = false
		m.Reveal = 0
		m.Focus = "art"
	}
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return os.WriteFile(path, []byte(m.View().Content+"\x1b[0m\n"), 0644)
}

// printBuildInfo reports the compile-time build identity as JSON.
func printBuildInfo() error {
	commit := buildCommit
	if commit == "unknown" && buildinfo.Commit != "unknown" {
		commit = buildinfo.Commit
	}
	built := buildTime
	if built == "unknown" && buildinfo.Built != "unknown" {
		built = buildinfo.Built
	}
	return buildinfo.WriteJSON(os.Stdout, "midnight-royale", ui.Version, commit, built, assets.Art)
}
