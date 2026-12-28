package ui

import (
	"context"
	"errors"
	"strings"
	"time"

	"midnight-royale/internal/profile"
	"midnight-royale/internal/progress"
)

const milestoneWriteTimeout = 500 * time.Millisecond

// ProfileCatalog constructs the immutable collection/character catalog from the
// shipped UI roster using stable machine IDs (never indices or labels).
func ProfileCatalog() profile.Catalog {
	cols := Collections()
	chars := ShippedCharacters()
	specs := make([]profile.CollectionSpec, 0, len(cols))
	for _, col := range cols {
		title, _ := col.PlaqueTitle()
		name := strings.TrimPrefix(title, "The ")
		var ids []string
		for _, ch := range chars {
			if ch.Collection == col.ID {
				ids = append(ids, ch.ID)
			}
		}
		specs = append(specs, profile.CollectionSpec{
			ID:           progressNamespace(col.ID),
			Name:         name,
			CharacterIDs: ids,
		})
	}
	return profile.NewCatalog(specs)
}

// ProfileSyncedMsg delivers an authoritative background sync snapshot (used by
// the installed desktop client's opt-in cloud sync) without disrupting play.
// Epoch pins the snapshot to the sync cycle that requested it so late replies
// arriving after Turn off sync can never overwrite local progress.
type ProfileSyncedMsg struct {
	Epoch    uint64
	Snapshot profile.Snapshot
}

// MergeProfileSnapshot unions an authoritative cloud snapshot into local
// progress (keeping the highest personal best and all earned gallery images)
// without interrupting gameplay or overwriting local preferences.
func (m *Model) MergeProfileSnapshot(snap profile.Snapshot) {
	cloned := snap.Clone()
	changed := false
	for colID, col := range cloned.Data.Collections {
		for charID, cp := range col.Characters {
			for _, img := range cp.EarnedImages {
				if m.Save.Earn(colID, charID, img) {
					changed = true
				}
			}
			if cp.Completed {
				if m.Save.Earn(colID, charID, progress.FinalArtworkImage) {
					changed = true
				}
			}
			if cp.BestScore != nil {
				if m.Save.RecordBest(colID, charID, *cp.BestScore) {
					changed = true
				}
			}
		}
	}
	if changed {
		m.syncCompletedMarkers()
		m.persistProgress()
	}
}

// ApplyProfileSnapshot replaces in-memory progress from an authoritative
// profile snapshot without altering live display, audio, or 18+ preferences.
// It recomputes every completion marker, clears transient gallery/hover/run
// state, and selects the profile's last collection/character when still valid.
func (m *Model) ApplyProfileSnapshot(snap profile.Snapshot) {
	cloned := snap.Clone()
	m.Save = cloned.Data
	m.syncCompletedMarkers()

	// Reset transient gallery, hover, and stale run state.
	m.GalleryDetail = false
	m.GalleryScroll = 0
	m.GalleryCursor = 0
	m.clearPointer()
	if m.Screen != "game" {
		m.abandonRun()
	}

	// Restore last saved collection/character by stable ID if still present.
	if cloned.LastCollectionID != "" {
		for _, col := range Collections() {
			if progressNamespace(col.ID) == cloned.LastCollectionID {
				m.SelectedCollection = col.ID
				m.Selected = 0
				if cloned.LastCharacterID != "" {
					if ch, ok := m.characterByID(cloned.LastCharacterID); ok && ch.Collection == col.ID {
						m.Selected = m.rosterPos(ch.ID)
					}
				}
				break
			}
		}
	}
}

func (m *Model) milestoneSource() string {
	if m.Config.Hosted {
		return profile.SourceSSH
	}
	return profile.SourceDesktop
}

// persistOnlineMilestone delivers one authoritative settled milestone to the
// attached profile or in-memory guest journal using a bounded synchronous write
// independent of any dying transport context.
func (m *Model) persistOnlineMilestone(ms SettledMilestone) {
	if m.Profile == nil {
		return
	}
	if ds, ok := m.Profile.(profile.DesktopSyncSession); ok && !ds.DesktopSyncState().SyncEnabled {
		return
	}
	err := m.deliverMilestone(ms)
	if err != nil {
		if errors.Is(err, profile.ErrGuestCapReached) {
			m.pendingMilestone = nil
			m.pendingMilestoneErr = err
			m.saveStatus = "Guest reward limit reached · Save progress with P"
			return
		}
		if errors.Is(err, profile.ErrRateLimited) {
			m.pendingMilestone = nil
			m.pendingMilestoneErr = err
			m.saveStatus = "Run rate limited"
			return
		}
		cp := ms
		m.pendingMilestone = &cp
		m.pendingMilestoneErr = err
		m.saveStatus = "Not saved · Retry"
		return
	}
	m.pendingMilestone = nil
	m.pendingMilestoneErr = nil
	if m.Profile.Attached() {
		m.saveStatus = "Saved"
	} else {
		m.saveStatus = ""
		if ms.Kind == MilestoneVictory && !m.guestVictoryHintShown {
			m.guestVictoryHintPending = true
		}
	}
}

func (m *Model) deliverMilestone(ms SettledMilestone) error {
	ctx, cancel := context.WithTimeout(context.Background(), milestoneWriteTimeout)
	defer cancel()

	switch ms.Kind {
	case MilestoneAdvance:
		return m.Profile.RecordImage(ctx, profile.ImageEvent{
			CollectionID: ms.CollectionID,
			CharacterID:  ms.CharacterID,
			Image:        ms.Image,
			EarnedAt:     ms.CompletedAt,
		})
	case MilestoneVictory:
		return m.Profile.RecordRun(ctx, profile.RunEvent{
			RunID:        ms.RunID,
			CollectionID: ms.CollectionID,
			CharacterID:  ms.CharacterID,
			ScoreVersion: ms.ScoreVersion,
			LostHands:    ms.LostHands,
			LostStages:   ms.LostStages,
			CompletedAt:  ms.CompletedAt,
			Source:       m.milestoneSource(),
		})
	default:
		return nil
	}
}

// HasPendingMilestoneSave reports whether an unacknowledged online write is
// waiting for retry or explicit dismissal before starting another attempt.
func (m *Model) HasPendingMilestoneSave() bool {
	return m.pendingMilestone != nil
}

// RetryPendingMilestone retries the exact unacknowledged milestone with its
// original immutable run ID.
func (m *Model) RetryPendingMilestone() error {
	if m.Profile == nil || m.pendingMilestone == nil {
		return nil
	}
	ms := *m.pendingMilestone
	if err := m.deliverMilestone(ms); err != nil {
		m.pendingMilestoneErr = err
		m.saveStatus = "Not saved · Retry"
		return err
	}
	m.pendingMilestone = nil
	m.pendingMilestoneErr = nil
	if m.Profile.Attached() {
		m.saveStatus = "Saved"
	} else {
		m.saveStatus = ""
	}
	return nil
}

// DiscardPendingMilestone clears an unresolved pending save after the player
// explicitly accepts continuing without persisting that event.
func (m *Model) DiscardPendingMilestone() {
	m.pendingMilestone = nil
	m.pendingMilestoneErr = nil
	m.saveStatus = ""
}
