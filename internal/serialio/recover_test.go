package serialio

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"go.bug.st/serial"
)

// device behaviours on the simulated bus
const (
	talk   = iota // sends a slider line every 10 ms
	silent        // opens but never sends anything
	stall         // sends a few lines, then goes silent
	wedge         // sends nothing, and Close does not unblock Read
)

// bus simulates USB serial ports being plugged and unplugged.
type bus struct {
	mu      sync.Mutex
	devices map[string]int  // name -> behaviour
	usb     map[string]bool // name -> is USB
	opens   map[string]int
}

func newBus() *bus {
	return &bus{devices: map[string]int{}, usb: map[string]bool{}, opens: map[string]int{}}
}

func (b *bus) plug(name string, behaviour int, usb bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.devices[name], b.usb[name] = behaviour, usb
}

func (b *bus) unplug(name string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.devices, name)
}

func (b *bus) openCount(name string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.opens[name]
}

func (b *bus) list() ([]PortInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []PortInfo
	for n := range b.devices {
		out = append(out, PortInfo{Name: n, USB: b.usb[n], Detailed: true})
	}
	return out, nil
}

func (b *bus) open(name string, _ int) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	behaviour, ok := b.devices[name]
	if !ok {
		return nil, &serial.PortError{} // see notFound below
	}
	b.opens[name]++
	sp := newSimPort(behaviour)
	sp.gone = func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		_, ok := b.devices[name]
		return !ok
	}
	return sp, nil
}

type simPort struct {
	behaviour int
	closed    chan struct{}
	once      sync.Once
	sent      int
	pending   []byte
	gone      func() bool // true once unplugged
}

func newSimPort(behaviour int) *simPort {
	return &simPort{behaviour: behaviour, closed: make(chan struct{})}
}

func (p *simPort) Read(buf []byte) (int, error) {
	if len(p.pending) > 0 {
		n := copy(buf, p.pending)
		p.pending = p.pending[n:]
		return n, nil
	}
	switch {
	case p.behaviour == wedge:
		select {} // never returns, even after Close
	case p.behaviour == silent, p.behaviour == stall && p.sent >= 5:
		<-p.closed
		return 0, errors.New("closed")
	}
	select {
	case <-p.closed:
		return 0, errors.New("closed")
	case <-time.After(10 * time.Millisecond):
	}
	if p.gone != nil && p.gone() {
		return 0, errors.New("device removed") // what a real unplug looks like
	}
	p.sent++
	p.pending = []byte("512|256\r\n")
	return p.Read(buf)
}

func (p *simPort) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}

// recorder collects statuses and values from Runner.Run.
type recorder struct {
	mu       sync.Mutex
	statuses []Status
	values   int
}

func (r *recorder) onValues([]int) { r.mu.Lock(); r.values++; r.mu.Unlock() }
func (r *recorder) onStatus(s Status) {
	r.mu.Lock()
	r.statuses = append(r.statuses, s)
	r.mu.Unlock()
}
func (r *recorder) valueCount() int { r.mu.Lock(); defer r.mu.Unlock(); return r.values }
func (r *recorder) has(pred func(Status) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, s := range r.statuses {
		if pred(s) {
			return true
		}
	}
	return false
}
func (r *recorder) count(state State) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, s := range r.statuses {
		if s.State == state {
			n++
		}
	}
	return n
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// fastRunner uses short timeouts so tests run quickly.
func fastRunner(b *bus) Runner {
	return Runner{
		Open: func(name string, baud int) (io.ReadCloser, error) {
			c, err := b.open(name, baud)
			if err != nil {
				return nil, notFound(name)
			}
			return c, nil
		},
		List:         b.list,
		Log:          slog.New(slog.NewTextHandler(io.Discard, nil)),
		AutoDetect:   true,
		RetryDelay:   10 * time.Millisecond,
		StallTimeout: 150 * time.Millisecond,
		CloseTimeout: 150 * time.Millisecond,
		ProbeTime:    150 * time.Millisecond,
		GiveUpAfter:  3,
		SlowRetry:    10 * time.Second, // long: tests must reconnect via hot-plug detection
		PollInterval: 10 * time.Millisecond,
	}
}

// notFound returns the error go.bug.st/serial gives for a missing port.
func notFound(name string) error {
	_, err := serial.Open("/nonexistent/"+name, &serial.Mode{BaudRate: 9600})
	return err
}

func start(t *testing.T, r Runner, port string) (*recorder, context.CancelFunc, chan struct{}) {
	t.Helper()
	rec := &recorder{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx, port, 9600, rec.onValues, rec.onStatus); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return rec, cancel, done
}

func TestNotFoundIsClassified(t *testing.T) {
	r := Runner{Open: OpenPort}
	r.defaults()
	if _, err := r.open("/nonexistent/port", 9600); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestStalledBoardIsReconnected(t *testing.T) {
	b := newBus()
	b.plug("COM3", stall, true)
	rec, _, _ := start(t, fastRunner(b), "COM3")

	eventually(t, "a no-data retry", func() bool {
		return rec.has(func(s Status) bool { return s.State == Retrying && errors.Is(s.Err, ErrNoData) })
	})
	eventually(t, "reopen", func() bool { return b.openCount("COM3") >= 2 })
}

func TestWedgedDriverIsReported(t *testing.T) {
	b := newBus()
	b.plug("COM3", wedge, true)
	r := fastRunner(b)
	r.AutoDetect = false
	rec, _, done := start(t, r, "COM3")

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the driver wedged")
	}
	if !rec.has(func(s Status) bool { return s.State == Wedged && errors.Is(s.Err, ErrWedged) }) {
		t.Fatalf("no Wedged status: %+v", rec.statuses)
	}
	if rec.count(Disconnected) != 0 {
		t.Fatal("Disconnected reported after Wedged")
	}
}

func TestBoardFoundOnNewPortName(t *testing.T) {
	b := newBus()
	b.plug("COM5", talk, true) // the board came back as COM5
	rec, _, _ := start(t, fastRunner(b), "COM3")

	eventually(t, "connected on COM5", func() bool {
		return rec.has(func(s Status) bool { return s.State == Connected && s.Port == "COM5" && s.PortChanged })
	})
	eventually(t, "values from COM5", func() bool { return rec.valueCount() > 3 })
}

func TestDetectionSkipsNonUSBPorts(t *testing.T) {
	b := newBus()
	b.plug("COM1", talk, false) // e.g. a built-in serial port with something on it
	rec, _, _ := start(t, fastRunner(b), "COM3")

	eventually(t, "waiting for board", func() bool { return rec.count(WaitingForBoard) > 0 })
	if n := b.openCount("COM1"); n != 0 {
		t.Fatalf("non-USB port was opened %d times", n)
	}
}

func TestReplugAfterWaiting(t *testing.T) {
	b := newBus()
	b.plug("COM3", talk, true)
	rec, _, _ := start(t, fastRunner(b), "COM3")
	eventually(t, "first connection", func() bool { return rec.valueCount() > 0 })

	b.unplug("COM3")
	eventually(t, "waiting for board", func() bool {
		return rec.has(func(s Status) bool { return s.State == WaitingForBoard })
	})

	before := rec.valueCount()
	b.plug("COM4", talk, true) // replugged; the OS gave it a new name
	eventually(t, "reconnected on COM4 via hot-plug (not the 10 s slow retry)", func() bool {
		return rec.has(func(s Status) bool { return s.State == Connected && s.Port == "COM4" })
	})
	eventually(t, "values after replug", func() bool { return rec.valueCount() > before })
}

func TestSilentPortLosesToWorkingBoard(t *testing.T) {
	b := newBus()
	b.plug("COM3", silent, true) // configured port: some other silent device now
	b.plug("COM7", talk, true)   // the board
	rec, _, _ := start(t, fastRunner(b), "COM3")

	eventually(t, "switched to COM7", func() bool {
		return rec.has(func(s Status) bool { return s.State == Connected && s.Port == "COM7" && s.PortChanged })
	})
}
