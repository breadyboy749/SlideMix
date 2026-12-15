package mixer

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"slidemix/internal/audio"
)

type fakeSession struct {
	key  string
	kind audio.Kind
	fail bool

	mu  sync.Mutex
	vol float32
	set int
}

func (s *fakeSession) Key() string      { return s.key }
func (s *fakeSession) Kind() audio.Kind { return s.kind }
func (s *fakeSession) SetVolume(v float32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return errors.New("gone")
	}
	s.vol, s.set = v, s.set+1
	return nil
}
func (s *fakeSession) volume() (float32, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.vol, s.set
}

type fakeBackend struct {
	mu       sync.Mutex
	sessions []audio.Session
	calls    int
	closed   bool
}

func (b *fakeBackend) Sessions() ([]audio.Session, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.calls++
	return slices.Clone(b.sessions), nil
}
func (b *fakeBackend) Close() error { b.closed = true; return nil }
func (b *fakeBackend) refreshes() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls
}

func newTestMixer(b *fakeBackend) (*Mixer, func()) {
	m := &Mixer{
		NewBackend: func() (audio.Backend, error) { return b, nil },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		MinRefresh: time.Hour, // make refreshes deterministic in tests
		MaxAge:     time.Hour,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	return m, func() { cancel(); <-done }
}

// flush waits until the Run goroutine has processed everything queued so far.
func flush(t *testing.T, m *Mixer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if m.SessionKeys(ctx) == nil {
		t.Fatal("mixer did not respond")
	}
}

func TestMoveSetsMappedSessions(t *testing.T) {
	master := &fakeSession{key: "master", kind: audio.KindMaster}
	spotify := &fakeSession{key: "spotify.exe", kind: audio.KindApp}
	chrome := &fakeSession{key: "chrome.exe", kind: audio.KindApp}
	chrome2 := &fakeSession{key: "chrome.exe", kind: audio.KindApp}
	b := &fakeBackend{sessions: []audio.Session{master, spotify, chrome, chrome2}}

	m, stop := newTestMixer(b)
	defer stop()
	m.SetMapping([][]string{{"Master"}, {" CHROME.exe ", "spotify.exe"}})

	m.Move(0, 0.5)
	m.Move(1, 0.25)
	m.Move(5, 1) // unmapped slider: ignored
	flush(t, m)

	if v, _ := master.volume(); v != 0.5 {
		t.Errorf("master = %v", v)
	}
	for _, s := range []*fakeSession{spotify, chrome, chrome2} {
		if v, _ := s.volume(); v != 0.25 {
			t.Errorf("%s = %v", s.key, v)
		}
	}
}

func TestUnmappedTarget(t *testing.T) {
	master := &fakeSession{key: "master", kind: audio.KindMaster}
	mapped := &fakeSession{key: "game.exe", kind: audio.KindApp}
	other := &fakeSession{key: "discord.exe", kind: audio.KindApp}
	b := &fakeBackend{sessions: []audio.Session{master, mapped, other}}

	m, stop := newTestMixer(b)
	defer stop()
	m.SetMapping([][]string{{"game.exe"}, {TargetUnmapped}})
	m.Move(1, 0.3)
	flush(t, m)

	if _, n := mapped.volume(); n != 0 {
		t.Error("mapped app changed by @unmapped")
	}
	if _, n := master.volume(); n != 0 {
		t.Error("master changed by @unmapped")
	}
	if v, _ := other.volume(); v != 0.3 {
		t.Errorf("unmapped app = %v", v)
	}
}

func TestCurrentTarget(t *testing.T) {
	game := &fakeSession{key: "game.exe", kind: audio.KindApp}
	other := &fakeSession{key: "other.exe", kind: audio.KindApp}
	b := &fakeBackend{sessions: []audio.Session{game, other}}

	m := &Mixer{
		NewBackend: func() (audio.Backend, error) { return b, nil },
		Foreground: func() []string { return []string{"game.exe"} },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	m.SetMapping([][]string{{TargetCurrent}})
	m.Move(0, 0.7)
	flush(t, m)

	if v, _ := game.volume(); v != 0.7 {
		t.Errorf("foreground app = %v", v)
	}
	if _, n := other.volume(); n != 0 {
		t.Error("background app changed")
	}
}

func TestFailedSetTriggersRefresh(t *testing.T) {
	stale := &fakeSession{key: "app.exe", kind: audio.KindApp, fail: true}
	b := &fakeBackend{sessions: []audio.Session{stale}}

	m, stop := newTestMixer(b)
	defer stop()
	m.SetMapping([][]string{{"app.exe"}})
	flush(t, m) // initial refresh
	before := b.refreshes()

	fresh := &fakeSession{key: "app.exe", kind: audio.KindApp}
	b.mu.Lock()
	b.sessions = []audio.Session{fresh}
	b.mu.Unlock()

	m.Move(0, 0.4)
	flush(t, m)

	if b.refreshes() <= before {
		t.Fatal("no refresh after failed set")
	}
	if v, _ := fresh.volume(); v != 0.4 {
		t.Fatalf("retry after refresh did not apply: %v", v)
	}
}

func TestMissingTargetRefreshIsRateLimited(t *testing.T) {
	b := &fakeBackend{}
	now := time.Unix(1000, 0)
	var mu sync.Mutex
	m := &Mixer{
		NewBackend: func() (audio.Backend, error) { return b, nil },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxAge:     time.Hour,
		MinRefresh: time.Second,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	m.SetMapping([][]string{{"notrunning.exe"}})

	// first move creates the backend (1 refresh); no forced refreshes after
	for i := 0; i < 20; i++ {
		m.Move(0, float32(i)/20)
		time.Sleep(time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := b.refreshes(); n > 1 {
		t.Fatalf("refreshed %d times within MinRefresh", n)
	}

	mu.Lock()
	now = now.Add(2 * time.Second)
	mu.Unlock()
	m.Move(0, 1)
	time.Sleep(50 * time.Millisecond)
	if n := b.refreshes(); n != 2 {
		t.Fatalf("expected a second refresh after MinRefresh, got %d", n)
	}
}

func TestBackendUnavailable(t *testing.T) {
	m := &Mixer{
		NewBackend: func() (audio.Backend, error) { return nil, errors.New("no sound server") },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	m.SetMapping([][]string{{"master"}})
	m.Move(0, 0.5) // must not panic or block

	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	if keys := m.SessionKeys(ctx2); len(keys) != 0 {
		t.Fatalf("expected no sessions, got %v", keys)
	}
}

func TestSessionKeysSortedUnique(t *testing.T) {
	b := &fakeBackend{sessions: []audio.Session{
		&fakeSession{key: "b.exe"}, &fakeSession{key: "a.exe"}, &fakeSession{key: "b.exe"},
	}}
	m, stop := newTestMixer(b)
	defer stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := m.SessionKeys(ctx)
	if !slices.Equal(got, []string{"a.exe", "b.exe"}) {
		t.Fatalf("got %v", got)
	}
}

func TestEmptySpecialTargetDoesNotRefresh(t *testing.T) {
	master := &fakeSession{key: "master", kind: audio.KindMaster}
	b := &fakeBackend{sessions: []audio.Session{master}}
	m := &Mixer{
		NewBackend: func() (audio.Backend, error) { return b, nil },
		Log:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		MaxAge:     time.Hour,
		MinRefresh: time.Nanosecond, // any missing named target would refresh
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	m.SetMapping([][]string{{"master"}, {TargetUnmapped, TargetCurrent}})

	for i := 0; i < 10; i++ {
		m.Move(1, float32(i)/10)
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	if n := b.refreshes(); n != 1 {
		t.Fatalf("special targets with no match caused %d refreshes, want 1", n)
	}
}
