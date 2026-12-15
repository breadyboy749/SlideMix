package engine

import (
	"context"
	"io"
	"log/slog"
	"os"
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
	cfg.Smoothing = config.SmoothOff // single lines must take effect immediately here

	e := New(log, cfg, m, runner)
	levels := make(chan []float32, 16)
	statuses := make(chan serialio.State, 16)
	inputs := make(chan serialio.Inputs, 64)
	e.OnLevels = func(l []float32) { levels <- l }
	e.OnStatus = func(s serialio.Status) { statuses <- s.State }
	e.OnInputs = func(in serialio.Inputs) {
		select {
		case inputs <- in:
		default:
		}
	}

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

	select {
	case in := <-inputs:
		if in.Line != "512" || len(in.Inputs) != 1 || in.Inputs[0].Raw != 512 {
			t.Fatalf("inputs = %+v", in)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no live input reported")
	}

	// Inverting re-applies the current position through the new setting.
	cfg.Invert = true
	e.Apply(cfg)
	io.WriteString(pw, "256\r\n")
	waitFor(t, func() bool { return app.get() == 0.75 })

	// With smoothing, a one-line spike is ignored but a held position is applied.
	cfg.Invert = false
	cfg.Smoothing = config.SmoothLight
	e.Apply(cfg)
	for i := 0; i < 10; i++ {
		io.WriteString(pw, "256\r\n")
	}
	waitFor(t, func() bool { return app.get() == 0.25 })
	io.WriteString(pw, "1000\r\n") // spike
	for i := 0; i < 10; i++ {
		io.WriteString(pw, "256\r\n")
	}
	time.Sleep(50 * time.Millisecond)
	if v := app.get(); v != 0.25 {
		t.Fatalf("spike reached the volume: %v", v)
	}
	for i := 0; i < 30; i++ {
		io.WriteString(pw, "768\r\n")
	}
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

// talker sends slider lines until closed.
type talker struct {
	closed chan struct{}
	once   sync.Once
}

func newTalker() *talker { return &talker{closed: make(chan struct{})} }
func (p *talker) Read(b []byte) (int, error) {
	select {
	case <-p.closed:
		return 0, io.EOF
	case <-time.After(5 * time.Millisecond):
		return copy(b, "512\r\n"), nil
	}
}
func (p *talker) Close() error { p.once.Do(func() { close(p.closed) }); return nil }

// hung never returns from Read, even after Close (a wedged driver).
type hung struct{}

func (hung) Read([]byte) (int, error) { select {} }
func (hung) Close() error             { return nil }

func quietMixer(log *slog.Logger) *mixer.Mixer {
	return &mixer.Mixer{NewBackend: func() (audio.Backend, error) { return &backend{}, nil }, Log: log}
}

func TestEngineAdoptsNewPort(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := serialio.Runner{
		Open: func(name string, _ int) (io.ReadCloser, error) {
			if name == "COM5" {
				return newTalker(), nil
			}
			return nil, os.ErrNotExist
		},
		List: func() ([]serialio.PortInfo, error) {
			return []serialio.PortInfo{{Name: "COM5", USB: true, Detailed: true}}, nil
		},
		RetryDelay: 10 * time.Millisecond,
		ProbeTime:  time.Second,
	}
	cfg := config.Default()
	cfg.Port = "COM3"
	cfg.AutoDetect = true
	e := New(log, cfg, quietMixer(log), runner)
	changed := make(chan string, 4)
	e.OnStatus = func(s serialio.Status) {
		if s.PortChanged {
			changed <- s.Port
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.Start(ctx)
	defer e.Disconnect()

	select {
	case p := <-changed:
		if p != "COM5" {
			t.Fatalf("changed to %q", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("board on COM5 not found")
	}
	if got := e.Config().Port; got != "COM5" {
		t.Fatalf("engine config port = %q, want COM5", got)
	}
}

func TestEngineAfterWedge(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	runner := serialio.Runner{
		Open:         func(string, int) (io.ReadCloser, error) { return hung{}, nil },
		List:         func() ([]serialio.PortInfo, error) { return nil, nil },
		StallTimeout: 100 * time.Millisecond,
		CloseTimeout: 100 * time.Millisecond,
	}
	cfg := config.Default()
	cfg.Port = "COM3"
	e := New(log, cfg, quietMixer(log), runner)
	states := make(chan serialio.State, 16)
	e.OnStatus = func(s serialio.Status) { states <- s.State }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.Start(ctx)

	waitState(t, states, serialio.Wedged)
	waitFor(t, func() bool { return !e.Connected() })

	// Disconnect must not hang and Connect must work again.
	done := make(chan struct{})
	go func() { e.Disconnect(); e.Connect(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Disconnect/Connect hung after a wedge")
	}
	waitState(t, states, serialio.Connecting)
	e.Disconnect()
}
