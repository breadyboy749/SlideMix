package engine

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"slidemix/internal/audio"
	"slidemix/internal/config"
	"slidemix/internal/mixer"
	"slidemix/internal/serialio"
)

type session struct {
	key string
	mu  sync.Mutex
	vol float32
}

func (s *session) Key() string      { return s.key }
func (s *session) Kind() audio.Kind { return audio.KindApp }
func (s *session) SetVolume(v float32) error {
	s.mu.Lock()
	s.vol = v
	s.mu.Unlock()
	return nil
}
func (s *session) get() float32 { s.mu.Lock(); defer s.mu.Unlock(); return s.vol }

type backend struct{ sessions []audio.Session }

func (b *backend) Sessions() ([]audio.Session, error) { return b.sessions, nil }
func (b *backend) Close() error                       { return nil }

// pipePort lets the test write serial lines.
type pipePort struct{ *io.PipeReader }

func TestEndToEnd(t *testing.T) {
	app := &session{key: "player.exe"}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m := &mixer.Mixer{
		NewBackend: func() (audio.Backend, error) { return &backend{[]audio.Session{app}}, nil },
		Log:        log,
	}

	pr, pw := io.Pipe()
	runner := serialio.Runner{Open: func(string, int) (io.ReadCloser, error) { return pipePort{pr}, nil }}

	cfg := config.Default()
	cfg.Port = "fake"
	cfg.Sliders = [][]string{{"player.exe"}}

	e := New(log, cfg, m, runner)
	levels := make(chan []float32, 16)
	statuses := make(chan serialio.State, 16)
	e.OnLevels = func(l []float32) { levels <- l }
	e.OnStatus = func(s serialio.Status) { statuses <- s.State }

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.Start(ctx)

	waitState(t, statuses, serialio.Connected)
	if _, err := io.WriteString(pw, "512\r\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case l := <-levels:
		if len(l) != 1 || l[0] != 0.5 {
			t.Fatalf("levels = %v", l)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no levels reported")
	}
	waitFor(t, func() bool { return app.get() == 0.5 })

	// Inverting re-applies the current position through the new setting.
	cfg.Invert = true
	e.Apply(cfg)
	io.WriteString(pw, "256\r\n")
	waitFor(t, func() bool { return app.get() == 0.75 })

	e.Disconnect()
	waitState(t, statuses, serialio.Disconnected)
	if e.Connected() {
		t.Fatal("still connected after Disconnect")
	}
}

func waitState(t *testing.T, ch <-chan serialio.State, want serialio.State) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case s := <-ch:
			if s == want {
				return
			}
		case <-timeout:
			t.Fatalf("state %v not reached", want)
		}
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
