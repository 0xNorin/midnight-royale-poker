package sshserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"midnight-royale/internal/profile"
	profilesqlite "midnight-royale/internal/profile/sqlite"
	"midnight-royale/internal/progress"
	"midnight-royale/internal/ui"
)

func loadRandRunID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func fileSizeBytes(path string) int64 {
	if info, err := os.Stat(path); err == nil {
		return info.Size()
	}
	return 0
}

// TestSSHProfileLoad exercises mixed profile create, restore, intermediate
// reward, victory run, guest-isolation, and simultaneous-commit burst workloads
// across 32, 128, and 256 concurrent sessions against isolated temporary SQLite
// storage, then closes and reopens the DB to verify zero lost acknowledged
// events and zero cross-profile contamination.
//
// Gated behind MR_SSH_LOAD=1 (driven by `make ssh-load`).
func TestSSHProfileLoad(t *testing.T) {
	if os.Getenv("MR_SSH_LOAD") == "" {
		t.Skip("run via make ssh-load")
	}

	tiers := []int{32}
	if v := os.Getenv("MR_SSH_PROFILE_TIERS"); v != "" {
		tiers = nil
		for _, part := range strings.Split(v, ",") {
			if n, err := strconv.Atoi(strings.TrimSpace(part)); err == nil && n > 0 {
				tiers = append(tiers, n)
			}
		}
	} else if v := os.Getenv("MR_SSH_SESSIONS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 32 {
			tiers = append(tiers, n)
		}
	}

	ctx := context.Background()
	cat := ui.ProfileCatalog()
	grRoster := cat.Roster(progress.GrandRivieraHotel)

	for _, tier := range tiers {
		t.Run(fmt.Sprintf("sessions=%d", tier), func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "profiles.sqlite")

			st, err := profilesqlite.Open(ctx, profilesqlite.Config{
				Path:            dbPath,
				DeletionLogPath: dbPath + ".deletions.log",
				Catalog:         cat,
				AllowCreate:     true,
				WriteTimeout:    2 * time.Second,
				LimiterConfig: profile.LimiterConfig{
					MaxFailedPerSessionPerMin: 100,
					MaxFailedPerIPPerMin:      10_000,
					MaxCreatesPerIPPerHour:    10_000,
					MaxGlobalCreatesPerHour:   100_000,
					MinRunInterval:            -1,
				},
			})
			if err != nil {
				t.Fatalf("open profile store: %v", err)
			}

			runtime.GC()
			rssBefore := readProcessRSSKiB()
			cpuBefore := cpuTimeSec()
			tStart := time.Now()

			// Split workload: 20% pure guests (must leave 0 rows), 80% saved profiles.
			guestCount := max(1, tier/5)
			savedCount := tier - guestCount

			type expectedProfile struct {
				code       string
				nick       string
				charID     string
				expectedRn int
			}
			expected := make([]expectedProfile, savedCount)
			var expMu sync.Mutex

			var latMu sync.Mutex
			var writeLat []time.Duration
			var ackRuns atomic.Int64
			var ackImages atomic.Int64
			var errs atomic.Int64

			// Synchronized burst gate so every saved session hits a victory
			// commit simultaneously.
			burstReady := make(chan struct{})
			var readyCount atomic.Int64

			var wg sync.WaitGroup

			// Launch guest sessions.
			for g := range guestCount {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					sess := st.NewSession(fmt.Sprintf("10.1.%d.%d", idx/250, idx%250))
					defer sess.Close()
					cid := grRoster[idx%len(grRoster)]
					_ = sess.RecordImage(ctx, profile.ImageEvent{
						CollectionID: progress.GrandRivieraHotel, CharacterID: cid, Image: 2, EarnedAt: time.Now().UTC(),
					})
					_ = sess.RecordRun(ctx, profile.RunEvent{
						RunID: loadRandRunID(), CollectionID: progress.GrandRivieraHotel, CharacterID: cid,
						ScoreVersion: progress.RoyalScoreVersion, LostHands: idx % 5, CompletedAt: time.Now().UTC(),
					})
				}(g)
			}

			// Launch saved-profile sessions: Create -> disconnect -> Restore ->
			// intermediate images (2, 3, 4) -> simultaneous burst victory + replay.
			for p := range savedCount {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					ip := fmt.Sprintf("10.2.%d.%d", idx/250, idx%250)
					nick := fmt.Sprintf("P%05d", idx)
					cid := grRoster[idx%len(grRoster)]

					// 1. Create profile.
					s1 := st.NewSession(ip)
					t0 := time.Now()
					res, err := s1.Create(ctx, nick)
					d := time.Since(t0)
					if err != nil {
						errs.Add(1)
						t.Errorf("player %d Create: %v", idx, err)
						_ = s1.Close()
						readyCount.Add(1)
						return
					}
					latMu.Lock()
					writeLat = append(writeLat, d)
					latMu.Unlock()
					_ = s1.Close()

					// 2. Restore on a new session with Save Code.
					s2 := st.NewSession(ip)
					defer s2.Close()
					t0 = time.Now()
					ch, err := s2.PrepareRestore(ctx, res.SaveCode)
					d = time.Since(t0)
					if err != nil || ch.NeedsMerge || ch.Nickname != nick {
						errs.Add(1)
						t.Errorf("player %d Restore: err=%v ch=%+v", idx, err, ch)
						readyCount.Add(1)
						return
					}
					latMu.Lock()
					writeLat = append(writeLat, d)
					latMu.Unlock()

					// 3. Intermediate advances (images 2, 3, 4).
					for _, img := range []int{2, 3, 4} {
						t0 = time.Now()
						err := s2.RecordImage(ctx, profile.ImageEvent{
							CollectionID: progress.GrandRivieraHotel, CharacterID: cid, Image: img, EarnedAt: time.Now().UTC(),
						})
						d = time.Since(t0)
						if err != nil {
							errs.Add(1)
							t.Errorf("player %d RecordImage(%d): %v", idx, img, err)
							readyCount.Add(1)
							return
						}
						ackImages.Add(1)
						latMu.Lock()
						writeLat = append(writeLat, d)
						latMu.Unlock()
					}

					// 4. Wait at barrier for simultaneous commit burst!
					if readyCount.Add(1) == int64(savedCount) {
						close(burstReady)
					}
					<-burstReady

					// 5. Burst victory + replay (2 runs per profile).
					for r := range 2 {
						t0 = time.Now()
						err := s2.RecordRun(ctx, profile.RunEvent{
							RunID:        loadRandRunID(),
							CollectionID: progress.GrandRivieraHotel,
							CharacterID:  cid,
							ScoreVersion: progress.RoyalScoreVersion,
							LostHands:    (idx + r) % 6,
							CompletedAt:  time.Now().UTC(),
						})
						d = time.Since(t0)
						if err != nil {
							errs.Add(1)
							t.Errorf("player %d RecordRun(%d): %v", idx, r, err)
							return
						}
						ackRuns.Add(1)
						latMu.Lock()
						writeLat = append(writeLat, d)
						latMu.Unlock()
					}

					expMu.Lock()
					expected[idx] = expectedProfile{code: res.SaveCode, nick: nick, charID: cid, expectedRn: 2}
					expMu.Unlock()
				}(p)
			}

			wg.Wait()

			metrics := st.Metrics()
			wall := time.Since(tStart)
			cpuUsed := cpuTimeSec() - cpuBefore
			rssPeak := readProcessRSSKiB()
			dbBytes := fileSizeBytes(dbPath)
			walBytes := fileSizeBytes(dbPath + "-wal")

			if err := st.Close(); err != nil {
				t.Fatalf("close store: %v", err)
			}

			// Reopen from disk after simulated restart and verify exact row counts
			// and zero cross-profile contamination.
			st2, err := profilesqlite.Open(ctx, profilesqlite.Config{
				Path:        dbPath,
				Catalog:     cat,
				AllowCreate: false,
				LimiterConfig: profile.LimiterConfig{
					MaxFailedPerSessionPerMin: 100,
					MaxFailedPerIPPerMin:      10_000,
				},
			})
			if err != nil {
				t.Fatalf("reopen after load: %v", err)
			}
			defer st2.Close()

			pRows, imgRows, runRows, err := st2.CountRows(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if errs.Load() != 0 {
				t.Fatalf("encountered %d write errors", errs.Load())
			}
			if pRows != savedCount {
				t.Fatalf("profiles=%d want %d (guests must leave zero rows)", pRows, savedCount)
			}
			if int64(runRows) != ackRuns.Load() || runRows != savedCount*2 {
				t.Fatalf("runs=%d ack=%d want=%d (lost acknowledged events!)", runRows, ackRuns.Load(), savedCount*2)
			}
			if imgRows != savedCount*4 {
				t.Fatalf("earned_images=%d want %d", imgRows, savedCount*4)
			}

			// Spot-check every restored profile for exact nickname and zero cross-profile leakage.
			for i, exp := range expected {
				s := st2.NewSession("127.0.0.1")
				ch, err := s.PrepareRestore(ctx, exp.code)
				if err != nil {
					_ = s.Close()
					t.Fatalf("post-restart restore %d: %v", i, err)
				}
				if ch.Nickname != exp.nick {
					_ = s.Close()
					t.Fatalf("cross-profile nickname leak: got %q want %q", ch.Nickname, exp.nick)
				}
				sum := profile.Summarize(ch.Snapshot.Data, cat)
				if sum.Collections[0].Recorded != 1 || sum.GalleryEarned != 4 {
					_ = s.Close()
					t.Fatalf("cross-profile progress leak for %s: %+v", exp.nick, sum)
				}
				_ = s.Close()
			}

			slices.Sort(writeLat)
			avgQueue := time.Duration(0)
			avgSQL := time.Duration(0)
			if totalOps := metrics.WritesOK; totalOps > 0 {
				avgQueue = time.Duration(metrics.QueueWaitNanos / totalOps)
				avgSQL = time.Duration(metrics.SQLTimeNanos / totalOps)
			}
			t.Logf("PROFILE_LOAD tier=%d saved=%d guests=%d dur=%v | writes_ok=%d failed=%d | e2e p50=%v p95=%v p99=%v max=%v | avg_queue=%v avg_sql=%v | RSS %.1f->%.1f MiB | CPU=%.2fs | DB=%d B WAL=%d B",
				tier, savedCount, guestCount, wall.Round(time.Millisecond),
				metrics.WritesOK, metrics.WritesFailed,
				percentile(writeLat, 50), percentile(writeLat, 95), percentile(writeLat, 99), writeLat[len(writeLat)-1],
				avgQueue, avgSQL,
				float64(rssBefore)/1024, float64(rssPeak)/1024,
				cpuUsed, dbBytes, walBytes,
			)
		})
	}
}

// TestProfileStorageDensityAndBackupRehearsal measures exact bytes per run
// (including tables, primary keys, and both runs indexes) on the final schema
// and rehearses online backup + deletion log replay recovery timing.
// Default runs 1,000 synthetic victories (~0.3s in normal tests); set
// MR_PROFILE_STORAGE_RUNS=100000 for the full 100k-run storage forecast.
func TestProfileStorageDensityAndBackupRehearsal(t *testing.T) {
	totalRuns := 1000
	profileCount := 20
	if v := os.Getenv("MR_PROFILE_STORAGE_RUNS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 100 {
			totalRuns = n
			if n >= 10000 {
				profileCount = 200
			}
		}
	}

	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "storage.sqlite")
	delLog := dbPath + ".deletions.log"
	cat := ui.ProfileCatalog()
	grRoster := cat.Roster(progress.GrandRivieraHotel)
	now := time.Unix(1750000000, 0).UTC()

	st, err := profilesqlite.Open(ctx, profilesqlite.Config{
		Path:            dbPath,
		DeletionLogPath: delLog,
		Catalog:         cat,
		AllowCreate:     true,
		WriteTimeout:    5 * time.Second,
		Now:             func() time.Time { return now },
		LimiterConfig: profile.LimiterConfig{
			MaxCreatesPerIPPerHour:  10_000,
			MaxGlobalCreatesPerHour: 100_000,
			MinRunInterval:          -1,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	runsPerProfile := totalRuns / profileCount
	var firstCode string
	for p := range profileCount {
		s := st.NewSession(fmt.Sprintf("10.9.%d.%d", p/250, p%250))
		res, err := s.Create(ctx, fmt.Sprintf("U%05d", p))
		if err != nil {
			t.Fatal(err)
		}
		if p == 0 {
			firstCode = res.SaveCode
		}
		for r := range runsPerProfile {
			cid := grRoster[r%len(grRoster)]
			if err := s.RecordRun(ctx, profile.RunEvent{
				RunID:        loadRandRunID(),
				CollectionID: progress.GrandRivieraHotel,
				CharacterID:  cid,
				ScoreVersion: progress.RoyalScoreVersion,
				LostHands:    r % 12,
				LostStages:   r % 3,
				CompletedAt:  now.Add(time.Duration(r) * time.Second),
			}); err != nil {
				t.Fatal(err)
			}
		}
		_ = s.Close()
	}

	// Rehearse online backup while live store is open, then delete profile 0,
	// then restore backup to scratch dir and replay deletion log + expiry.
	backupPath := filepath.Join(dir, "online-backup.sqlite")
	bStart := time.Now()
	if err := st.Backup(ctx, backupPath); err != nil {
		t.Fatalf("online backup: %v", err)
	}
	backupDur := time.Since(bStart)

	sDel := st.NewSession("10.9.0.0")
	if _, err := sDel.PrepareRestore(ctx, firstCode); err != nil {
		t.Fatal(err)
	}
	if err := sDel.Delete(ctx, firstCode); err != nil {
		t.Fatal(err)
	}
	_ = sDel.Close()

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// Measure backup file size (compact checkpointed DB with all indexes).
	backupSize := fileSizeBytes(backupPath)
	bytesPerRun := float64(backupSize) / float64(profileCount*runsPerProfile)

	// Rehearse restore to isolated scratch directory with deletion replay.
	rStart := time.Now()
	scratchDB := filepath.Join(t.TempDir(), "restored.sqlite")
	raw, err := os.ReadFile(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(scratchDB, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	replayed, err := profilesqlite.ReplayDeletionsAndExpiry(ctx, scratchDB, delLog, now, profile.DefaultRetentionDays)
	if err != nil || replayed != 1 {
		t.Fatalf("ReplayDeletionsAndExpiry = (%d, %v), want (1, nil)", replayed, err)
	}
	if err := profilesqlite.VerifyDatabase(ctx, scratchDB); err != nil {
		t.Fatalf("VerifyDatabase(restored): %v", err)
	}
	restoreDur := time.Since(rStart)

	t.Logf("STORAGE_DENSITY runs=%d profiles=%d | backup_db=%d B (%.1f B/run incl. tables & indexes) | 365d forecast: 1k/day=%.1f MiB, 10k/day=%.1f MiB, 100k/day=%.1f GiB | online_backup=%v restore_rehearsal=%v",
		profileCount*runsPerProfile, profileCount, backupSize, bytesPerRun,
		bytesPerRun*1000*365/(1<<20),
		bytesPerRun*10000*365/(1<<20),
		bytesPerRun*100000*365/(1<<30),
		backupDur.Round(time.Millisecond),
		restoreDur.Round(time.Millisecond),
	)
}
