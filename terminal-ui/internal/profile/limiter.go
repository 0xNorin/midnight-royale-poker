package profile

import (
	"sync"
	"time"
)

// LimiterConfig configures in-memory throttling for profile creation and Save
// Code verification. Limits expire automatically; no IP identity is persisted.
type LimiterConfig struct {
	MaxFailedPerSessionPerMin int
	MaxFailedPerIPPerMin      int
	MaxCreatesPerIPPerHour    int
	MaxGlobalCreatesPerHour   int
	MaxTrackedKeys            int
	Now                       func() time.Time
}

// DefaultLimiterConfig returns the starting throttling limits proposed in the
// implementation brief.
func DefaultLimiterConfig() LimiterConfig {
	return LimiterConfig{
		MaxFailedPerSessionPerMin: 5,
		MaxFailedPerIPPerMin:      20,
		MaxCreatesPerIPPerHour:    5,
		MaxGlobalCreatesPerHour:   200,
		MaxTrackedKeys:            10_000,
		Now:                       time.Now,
	}
}

// Limiter provides bounded, expiring sliding-window rate limits for Save Code
// verification failures and profile creation.
type Limiter struct {
	mu           sync.Mutex
	cfg          LimiterConfig
	failSession  map[string][]time.Time
	failIP       map[string][]time.Time
	createIP     map[string][]time.Time
	createGlobal []time.Time
}

// NewLimiter builds a bounded in-memory Limiter.
func NewLimiter(cfg LimiterConfig) *Limiter {
	def := DefaultLimiterConfig()
	if cfg.MaxFailedPerSessionPerMin <= 0 {
		cfg.MaxFailedPerSessionPerMin = def.MaxFailedPerSessionPerMin
	}
	if cfg.MaxFailedPerIPPerMin <= 0 {
		cfg.MaxFailedPerIPPerMin = def.MaxFailedPerIPPerMin
	}
	if cfg.MaxCreatesPerIPPerHour <= 0 {
		cfg.MaxCreatesPerIPPerHour = def.MaxCreatesPerIPPerHour
	}
	if cfg.MaxGlobalCreatesPerHour <= 0 {
		cfg.MaxGlobalCreatesPerHour = def.MaxGlobalCreatesPerHour
	}
	if cfg.MaxTrackedKeys <= 0 {
		cfg.MaxTrackedKeys = def.MaxTrackedKeys
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Limiter{
		cfg:         cfg,
		failSession: make(map[string][]time.Time),
		failIP:      make(map[string][]time.Time),
		createIP:    make(map[string][]time.Time),
	}
}

func pruneWindow(ts []time.Time, cutoff time.Time) []time.Time {
	keep := 0
	for _, t := range ts {
		if t.After(cutoff) {
			ts[keep] = t
			keep++
		}
	}
	return ts[:keep]
}

func pruneMap(m map[string][]time.Time, cutoff time.Time, maxKeys int) {
	for k, ts := range m {
		pruned := pruneWindow(ts, cutoff)
		if len(pruned) == 0 {
			delete(m, k)
		} else {
			m[k] = pruned
		}
	}
	if len(m) <= maxKeys {
		return
	}
	// Evict oldest-last-seen entries if still above cap.
	for len(m) > maxKeys {
		var oldestKey string
		var oldestTime time.Time
		first := true
		for k, ts := range m {
			last := ts[len(ts)-1]
			if first || last.Before(oldestTime) {
				oldestKey = k
				oldestTime = last
				first = false
			}
		}
		if first {
			break
		}
		delete(m, oldestKey)
	}
}

// AllowVerify checks whether a Save Code verification attempt is permitted for
// sessionKey and source ip without recording a failure.
func (l *Limiter) AllowVerify(sessionKey, ip string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.cfg.Now()
	cutoff := now.Add(-time.Minute)

	if sessionKey != "" {
		ts := pruneWindow(l.failSession[sessionKey], cutoff)
		if len(ts) == 0 {
			delete(l.failSession, sessionKey)
		} else {
			l.failSession[sessionKey] = ts
		}
		if len(ts) >= l.cfg.MaxFailedPerSessionPerMin {
			return ErrRateLimited
		}
	}
	if ip != "" {
		ts := pruneWindow(l.failIP[ip], cutoff)
		if len(ts) == 0 {
			delete(l.failIP, ip)
		} else {
			l.failIP[ip] = ts
		}
		if len(ts) >= l.cfg.MaxFailedPerIPPerMin {
			return ErrRateLimited
		}
	}
	return nil
}

// RecordVerifyFailure records one failed Save Code lookup or deletion check.
func (l *Limiter) RecordVerifyFailure(sessionKey, ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.cfg.Now()
	cutoff := now.Add(-time.Minute)

	if sessionKey != "" {
		if len(l.failSession) >= l.cfg.MaxTrackedKeys {
			pruneMap(l.failSession, cutoff, l.cfg.MaxTrackedKeys-1)
		}
		l.failSession[sessionKey] = append(pruneWindow(l.failSession[sessionKey], cutoff), now)
	}
	if ip != "" {
		if len(l.failIP) >= l.cfg.MaxTrackedKeys {
			pruneMap(l.failIP, cutoff, l.cfg.MaxTrackedKeys-1)
		}
		l.failIP[ip] = append(pruneWindow(l.failIP[ip], cutoff), now)
	}
}

// ForgetSession removes per-session throttle entries on disconnect.
func (l *Limiter) ForgetSession(sessionKey string) {
	if sessionKey == "" {
		return
	}
	l.mu.Lock()
	delete(l.failSession, sessionKey)
	l.mu.Unlock()
}

// AllowCreate checks and reserves one profile-creation slot against per-IP and
// global hourly limits. Call RefundCreate if creation fails before committing a
// new profile (e.g. transient DB error or invalid nickname).
func (l *Limiter) AllowCreate(ip string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.cfg.Now()
	cutoff := now.Add(-time.Hour)

	l.createGlobal = pruneWindow(l.createGlobal, cutoff)
	if len(l.createGlobal) >= l.cfg.MaxGlobalCreatesPerHour {
		return ErrRateLimited
	}
	if ip != "" {
		ts := pruneWindow(l.createIP[ip], cutoff)
		if len(ts) == 0 {
			delete(l.createIP, ip)
		} else {
			l.createIP[ip] = ts
		}
		if len(ts) >= l.cfg.MaxCreatesPerIPPerHour {
			return ErrRateLimited
		}
		if len(l.createIP) >= l.cfg.MaxTrackedKeys {
			pruneMap(l.createIP, cutoff, l.cfg.MaxTrackedKeys-1)
		}
		l.createIP[ip] = append(ts, now)
	}
	l.createGlobal = append(l.createGlobal, now)
	return nil
}

// RefundCreate reverts the most recent creation slot when a create attempt
// failed validation or storage before creating a profile.
func (l *Limiter) RefundCreate(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.createGlobal) > 0 {
		l.createGlobal = l.createGlobal[:len(l.createGlobal)-1]
	}
	if ip != "" {
		if ts := l.createIP[ip]; len(ts) > 0 {
			if len(ts) == 1 {
				delete(l.createIP, ip)
			} else {
				l.createIP[ip] = ts[:len(ts)-1]
			}
		}
	}
}

// Reservations enforces one live writer per profile within a single server
// process. Reservations are acquired atomically on verified restore/create and
// released on cancel, failure, delete, or session close.
type Reservations struct {
	mu     sync.Mutex
	owners map[string]string // profileID -> ownerSessionID
}

// NewReservations creates an empty reservation table.
func NewReservations() *Reservations {
	return &Reservations{owners: make(map[string]string)}
}

// TryAcquire atomically reserves profileID for ownerID. Returns false if
// another session already holds the profile.
func (r *Reservations) TryAcquire(profileID, ownerID string) bool {
	if profileID == "" || ownerID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if cur, exists := r.owners[profileID]; exists {
		return cur == ownerID
	}
	r.owners[profileID] = ownerID
	return true
}

// Release frees profileID only when held by ownerID.
func (r *Reservations) Release(profileID, ownerID string) {
	if profileID == "" || ownerID == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.owners[profileID] == ownerID {
		delete(r.owners, profileID)
	}
}

// IsReserved reports whether any live session holds profileID.
func (r *Reservations) IsReserved(profileID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.owners[profileID]
	return ok
}

// ActiveIDs returns a snapshot of all currently reserved profile IDs.
func (r *Reservations) ActiveIDs() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.owners))
	for id := range r.owners {
		out = append(out, id)
	}
	return out
}
