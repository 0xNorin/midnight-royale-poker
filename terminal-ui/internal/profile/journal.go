package profile

import (
	"slices"
	"sync"
)

const (
	// DefaultMaxGuestWins caps in-memory guest victories per SSH connection so
	// an unbounded session cannot exhaust server memory.
	DefaultMaxGuestWins = 1000
	// GuestCapWarnMargin prompts the player to save before reaching the cap.
	GuestCapWarnMargin = 50
)

type imageKey struct {
	collectionID string
	characterID  string
	image        int
}

// GuestJournal records eligible rewards earned during an unattached guest
// session strictly in memory. Nothing is persisted until the player explicitly
// creates a Save Code or confirms merging into an existing profile.
type GuestJournal struct {
	mu      sync.Mutex
	maxWins int
	images  map[imageKey]ImageEvent
	runs    []RunEvent
	runIDs  map[string]struct{}
}

// NewGuestJournal creates a bounded in-memory guest reward journal.
func NewGuestJournal(maxWins int) *GuestJournal {
	if maxWins <= 0 {
		maxWins = DefaultMaxGuestWins
	}
	return &GuestJournal{
		maxWins: maxWins,
		images:  make(map[imageKey]ImageEvent),
		runIDs:  make(map[string]struct{}),
	}
}

// AddImage stores a distinct earned intermediate image (2..4), preserving the
// earliest earn time.
func (j *GuestJournal) AddImage(ev ImageEvent) error {
	if err := ev.Validate(); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	k := imageKey{ev.CollectionID, ev.CharacterID, ev.Image}
	if _, exists := j.images[k]; !exists {
		j.images[k] = ev
	}
	return nil
}

// HasRun reports whether runID is already present in this guest journal.
func (j *GuestJournal) HasRun(runID string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	_, ok := j.runIDs[runID]
	return ok
}

// AddRun appends an eligible completed run (including weaker replays and ties)
// deduplicated by RunID. Returns ErrGuestCapReached instead of silently
// truncating when full.
func (j *GuestJournal) AddRun(ev RunEvent) error {
	if _, err := ev.ValidateAndScore(); err != nil {
		return err
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if _, dup := j.runIDs[ev.RunID]; dup {
		return nil
	}
	if len(j.runs) >= j.maxWins {
		return ErrGuestCapReached
	}
	j.runIDs[ev.RunID] = struct{}{}
	j.runs = append(j.runs, ev)
	return nil
}

// Stats returns counts and cap indicators for UI prompts.
func (j *GuestJournal) Stats() GuestStats {
	j.mu.Lock()
	defer j.mu.Unlock()
	wins := len(j.runs)
	imgs := len(j.images)
	warnAt := j.maxWins - GuestCapWarnMargin
	if warnAt < 1 {
		warnAt = 1
	}
	return GuestStats{
		Wins:       wins,
		Images:     imgs,
		MaxWins:    j.maxWins,
		NearCap:    wins >= warnAt && wins < j.maxWins,
		AtCap:      wins >= j.maxWins,
		HasRewards: wins > 0 || imgs > 0,
	}
}

// Snapshot returns stable copies of all recorded guest images and runs.
func (j *GuestJournal) Snapshot() ([]ImageEvent, []RunEvent) {
	j.mu.Lock()
	defer j.mu.Unlock()
	imgs := make([]ImageEvent, 0, len(j.images))
	for _, ev := range j.images {
		imgs = append(imgs, ev)
	}
	slices.SortFunc(imgs, func(a, b ImageEvent) int {
		if a.CollectionID != b.CollectionID {
			if a.CollectionID < b.CollectionID {
				return -1
			}
			return 1
		}
		if a.CharacterID != b.CharacterID {
			if a.CharacterID < b.CharacterID {
				return -1
			}
			return 1
		}
		return a.Image - b.Image
	})
	runs := slices.Clone(j.runs)
	return imgs, runs
}

// Clear wipes all in-memory guest rewards after promotion or disconnect.
func (j *GuestJournal) Clear() {
	j.mu.Lock()
	defer j.mu.Unlock()
	clear(j.images)
	j.runs = nil
	clear(j.runIDs)
}
