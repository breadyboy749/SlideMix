// Package mixer applies slider positions to audio sessions.
//
// All audio work happens on one goroutine (Run), which on Windows is pinned
// to a single COM-initialised OS thread. Other goroutines only hand it
// requests: Move never blocks, and only the newest value of each slider is
// applied, so a fast-moving slider cannot build up a backlog.
package mixer

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"slidemix/internal/audio"
)

// Special targets understood in addition to session keys.
const (
	TargetUnmapped = "@unmapped" // every app not mapped to any slider
	TargetCurrent  = "@current"  // the app in the foreground window (Windows)
)

// Timing defaults; see Mixer fields.
const (
	defaultMaxAge     = 3 * time.Second
	defaultMinRefresh = time.Second
	defaultRetry      = 3 * time.Second
)

// Mixer maps sliders to sessions and sets their volumes.
type Mixer struct {
	// NewBackend creates the audio backend; it is called on the Run goroutine.
	NewBackend func() (audio.Backend, error)
	// LockThread prepares the Run goroutine (COM on Windows).
	LockThread func() (func(), error)
	// Foreground returns the names of the foreground app (for TargetCurrent).
	Foreground func() []string
	Log        *slog.Logger

	// MaxAge is how old the session list may get before a slider move
	// refreshes it, so newly started apps and device changes are picked up.
	MaxAge time.Duration
	// MinRefresh limits refreshes triggered by targets that were not found.
	MinRefresh time.Duration
	Now        func() time.Time

	mu       sync.Mutex
	mapping  [][]string // lower-cased targets per slider
	pending  map[int]float32
	requests []func()
	wake     chan struct{}

	// owned by the Run goroutine
	backend     audio.Backend
	sessions    []audio.Session
	lastRefresh time.Time
	backendErr  time.Time
}

// New returns a Mixer that uses the real audio backend for this platform.
func New(log *slog.Logger) *Mixer {
	return &Mixer{
		NewBackend: audio.New,
		LockThread: audio.LockThread,
		Foreground: audio.ForegroundProcessNames,
		Log:        log,
	}
}

func (m *Mixer) init() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.wake == nil {
		m.wake = make(chan struct{}, 1)
		m.pending = map[int]float32{}
	}
	if m.MaxAge == 0 {
		m.MaxAge = defaultMaxAge
	}
	if m.MinRefresh == 0 {
		m.MinRefresh = defaultMinRefresh
	}
	if m.Now == nil {
		m.Now = time.Now
	}
	if m.Log == nil {
		m.Log = slog.Default()
	}
	if m.Foreground == nil {
		m.Foreground = func() []string { return nil }
	}
	if m.LockThread == nil {
		m.LockThread = func() (func(), error) { return func() {}, nil }
	}
}

func (m *Mixer) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// SetMapping replaces the slider-to-target mapping. Safe for concurrent use.
func (m *Mixer) SetMapping(sliders [][]string) {
	m.init()
	mapping := make([][]string, len(sliders))
	for i, targets := range sliders {
		for _, t := range targets {
			if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
				mapping[i] = append(mapping[i], t)
			}
		}
	}
	m.mu.Lock()
	m.mapping = mapping
	m.mu.Unlock()
}

// Move queues a new slider value. It never blocks. Safe for concurrent use.
func (m *Mixer) Move(slider int, value float32) {
	m.init()
	m.mu.Lock()
	m.pending[slider] = value
	m.mu.Unlock()
	m.signal()
}

// SessionKeys returns the names of all controllable sessions, refreshing the
// list first. It blocks until the Run goroutine answers or ctx ends.
func (m *Mixer) SessionKeys(ctx context.Context) []string {
	m.init()
	res := make(chan []string, 1)
	m.mu.Lock()
	m.requests = append(m.requests, func() {
		m.refresh(true)
		keys := make([]string, 0, len(m.sessions))
		for _, s := range m.sessions {
			keys = append(keys, s.Key())
		}
		slices.Sort(keys)
		res <- slices.Compact(keys)
	})
	m.mu.Unlock()
	m.signal()

	select {
	case k := <-res:
		return k
	case <-ctx.Done():
		return nil
	}
}

// Run processes requests until ctx is cancelled.
func (m *Mixer) Run(ctx context.Context) error {
	m.init()
	unlock, err := m.LockThread()
	if err != nil {
		return err
	}
	defer unlock()
	defer m.closeBackend()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-m.wake:
		}

		m.mu.Lock()
		reqs := m.requests
		m.requests = nil
		moves := m.pending
		m.pending = map[int]float32{}
		mapping := m.mapping
		m.mu.Unlock()

		// moves first, so a request answered below reflects every earlier Move
		if len(moves) > 0 {
			m.applyMoves(mapping, moves)
		}
		for _, r := range reqs {
			r()
		}
	}
}

func (m *Mixer) closeBackend() {
	if m.backend != nil {
		m.backend.Close()
		m.backend = nil
		m.sessions = nil
	}
}

// refresh reloads the session list. Without force it only runs if the list is
// older than MinRefresh. It returns false if no backend is available.
func (m *Mixer) refresh(force bool) bool {
	now := m.Now()
	if !force && now.Sub(m.lastRefresh) < m.MinRefresh {
		return m.backend != nil
	}

	if m.backend == nil {
		// don't hammer a missing sound server on every slider move
		if now.Sub(m.backendErr) < defaultRetry && !m.backendErr.IsZero() {
			return false
		}
		b, err := m.NewBackend()
		if err != nil {
			m.backendErr = now
			m.Log.Warn("audio backend unavailable", "error", err)
			return false
		}
		m.backend = b
	}

	sessions, err := m.backend.Sessions()
	m.lastRefresh = now
	if err != nil {
		// The connection may be dead (e.g. the sound server restarted):
		// drop it and reconnect on the next refresh.
		m.Log.Warn("listing audio sessions failed", "error", err)
		m.closeBackend()
		return false
	}
	m.sessions = sessions
	m.Log.Debug("audio sessions refreshed", "count", len(sessions))
	return true
}

func (m *Mixer) applyMoves(mapping [][]string, moves map[int]float32) {
	if m.backend == nil || m.Now().Sub(m.lastRefresh) >= m.MaxAge {
		if !m.refresh(true) {
			return
		}
	}

	failed := false
	missing := false
	for slider, value := range moves {
		if slider < 0 || slider >= len(mapping) {
			continue
		}
		if m.anyNamedTargetMissing(mapping[slider]) {
			missing = true
		}
		for _, s := range m.resolve(mapping, mapping[slider]) {
			if err := s.SetVolume(value); err != nil {
				m.Log.Debug("set volume failed", "session", s.Key(), "error", err)
				failed = true
			}
		}
	}

	switch {
	case failed:
		// a session or device went away: refresh and apply once more
		if m.refresh(true) {
			m.applyOnce(mapping, moves)
		}
	case missing:
		// the app may have just started; refresh (rate-limited) and retry
		before := m.lastRefresh
		if m.refresh(false) && m.lastRefresh != before {
			m.applyOnce(mapping, moves)
		}
	}
}

func (m *Mixer) applyOnce(mapping [][]string, moves map[int]float32) {
	for slider, value := range moves {
		if slider < 0 || slider >= len(mapping) {
			continue
		}
		for _, s := range m.resolve(mapping, mapping[slider]) {
			if err := s.SetVolume(value); err != nil {
				m.Log.Warn("set volume failed", "session", s.Key(), "error", err)
			}
		}
	}
}

// resolve returns the sessions matched by targets, without duplicates.
func (m *Mixer) resolve(mapping [][]string, targets []string) []audio.Session {
	var out []audio.Session
	seen := map[audio.Session]bool{}
	add := func(s audio.Session) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}

	for _, t := range targets {
		switch t {
		case TargetUnmapped:
			mapped := mappedKeys(mapping)
			for _, s := range m.sessions {
				if s.Kind() == audio.KindApp && !mapped[s.Key()] {
					add(s)
				}
			}
		case TargetCurrent:
			for _, name := range m.Foreground() {
				for _, s := range m.sessions {
					if s.Kind() == audio.KindApp && s.Key() == name {
						add(s)
					}
				}
			}
		default:
			for _, s := range m.sessions {
				if s.Key() == t {
					add(s)
				}
			}
		}
	}
	return out
}

// anyNamedTargetMissing reports whether a plain target (app, device, master...)
// has no session. Special targets may legitimately match nothing, so they
// never trigger a refresh.
func (m *Mixer) anyNamedTargetMissing(targets []string) bool {
	for _, t := range targets {
		if strings.HasPrefix(t, "@") {
			continue
		}
		found := false
		for _, s := range m.sessions {
			if s.Key() == t {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func mappedKeys(mapping [][]string) map[string]bool {
	keys := map[string]bool{}
	for _, targets := range mapping {
		for _, t := range targets {
			if !strings.HasPrefix(t, "@") {
				keys[t] = true
			}
		}
	}
	return keys
}
