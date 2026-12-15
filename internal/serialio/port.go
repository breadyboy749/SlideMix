package serialio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"runtime"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"go.bug.st/serial"
	"go.bug.st/serial/enumerator"
)

// State describes the serial connection.
type State int

// Connection states reported through Status.
const (
	Disconnected State = iota
	Connecting
	Connected
	Retrying // the port failed, vanished or went silent; a retry is scheduled
	// WaitingForBoard means several attempts failed and no board could be
	// found. The user should replug it; Runner reconnects as soon as a
	// serial port appears.
	WaitingForBoard
	// Wedged means the serial driver stopped responding (closing the port
	// did not stop a pending read). Only restarting the process recovers;
	// Run has returned.
	Wedged
)

func (s State) String() string {
	switch s {
	case Connecting:
		return "connecting"
	case Connected:
		return "connected"
	case Retrying:
		return "retrying"
	case WaitingForBoard:
		return "waiting for board"
	case Wedged:
		return "wedged"
	default:
		return "disconnected"
	}
}

// Status is reported whenever the connection state changes.
type Status struct {
	State State
	Port  string
	Err   error // why the last attempt failed (Retrying, WaitingForBoard, Wedged)
	// PortChanged is set (with State Connected) when the board was found on a
	// different port than the configured one.
	PortChanged bool
}

// Errors reported in Status.Err.
var (
	// ErrNoData: the port opened but no valid slider line arrived in time.
	// Usually a wrong speed setting, a non-slider device, or a hung board.
	ErrNoData = errors.New("no slider data received")
	// ErrWedged: the driver did not release the port after it was closed.
	ErrWedged = errors.New("serial driver stopped responding")
	// ErrNotFound: the port does not exist (unplugged).
	ErrNotFound = errors.New("port not found")
)

// OpenFunc opens a serial port. It exists so tests can supply fake ports.
type OpenFunc func(port string, baud int) (io.ReadCloser, error)

// OpenPort opens a real serial port with 8N1 framing. It only reads; nothing
// is ever written to the device.
func OpenPort(port string, baud int) (io.ReadCloser, error) {
	p, err := serial.Open(port, &serial.Mode{
		BaudRate: baud,
		DataBits: 8,
		Parity:   serial.NoParity,
		StopBits: serial.OneStopBit,
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// IsBusy reports whether err means another program has the port open
// (often the Arduino IDE's serial monitor, or a second copy of this app).
func IsBusy(err error) bool {
	var pe *serial.PortError
	return errors.As(err, &pe) && pe.Code() == serial.PortBusy
}

// Ports lists the serial ports present on this machine, sorted by name.
func Ports() ([]string, error) {
	ports, err := serial.GetPortsList()
	if err != nil {
		return nil, fmt.Errorf("list serial ports: %w", err)
	}
	sort.Strings(ports)
	return ports, nil
}

// PortInfo describes a port for automatic board detection.
type PortInfo struct {
	Name string
	// USB is true for USB serial adapters (every Arduino-style board).
	USB bool
	// Detailed is false when the OS gave no details; USB is then guessed
	// from the name.
	Detailed bool
}

// ListFunc lists ports. It exists so tests can simulate plugging and unplugging.
type ListFunc func() ([]PortInfo, error)

// ListPorts lists serial ports, with USB details where the OS provides them.
func ListPorts() ([]PortInfo, error) {
	details, err := enumerator.GetDetailedPortsList()
	if err == nil && len(details) > 0 {
		out := make([]PortInfo, 0, len(details))
		for _, d := range details {
			out = append(out, PortInfo{Name: d.Name, USB: d.IsUSB, Detailed: true})
		}
		return out, nil
	}
	names, err := serial.GetPortsList()
	if err != nil {
		return nil, fmt.Errorf("list serial ports: %w", err)
	}
	out := make([]PortInfo, 0, len(names))
	for _, n := range names {
		out = append(out, PortInfo{Name: n, USB: looksLikeUSB(n)})
	}
	return out, nil
}

// looksLikeUSB guesses from the name whether a port is a USB serial adapter.
func looksLikeUSB(name string) bool {
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(strings.ToUpper(name), "COM")
	}
	return strings.Contains(name, "ttyUSB") || strings.Contains(name, "ttyACM")
}

// maxLineLength bounds a single line; longer input is discarded as garbage.
const maxLineLength = 256

// Runner keeps a serial connection alive: it reconnects after failures,
// restarts a connection that goes silent, finds the board if it moved to
// another port, and tells the user to replug it when nothing works.
type Runner struct {
	Open OpenFunc
	List ListFunc
	Log  *slog.Logger

	// AutoDetect looks for the board on other USB serial ports when the
	// configured port is missing or silent. Ports are only read from.
	AutoDetect bool

	RetryDelay   time.Duration // between attempts (default 1 s)
	StallTimeout time.Duration // silence that counts as a dead connection (default 5 s)
	CloseTimeout time.Duration // how long a close may take before the driver is declared wedged (default 3 s)
	ProbeTime    time.Duration // how long to listen to a candidate port (default 3 s)
	GiveUpAfter  int           // failed attempts before WaitingForBoard (default 5)
	SlowRetry    time.Duration // retry interval while waiting for the board (default 15 s)
	PollInterval time.Duration // how often to look for new ports while waiting (default 1 s)
}

func (r *Runner) defaults() {
	if r.Open == nil {
		r.Open = OpenPort
	}
	if r.List == nil {
		r.List = ListPorts
	}
	if r.Log == nil {
		r.Log = slog.Default()
	}
	set := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	set(&r.RetryDelay, time.Second)
	set(&r.StallTimeout, 5*time.Second)
	set(&r.CloseTimeout, 3*time.Second)
	set(&r.ProbeTime, 3*time.Second)
	set(&r.SlowRetry, 15*time.Second)
	set(&r.PollInterval, time.Second)
	if r.GiveUpAfter <= 0 {
		r.GiveUpAfter = 5
	}
}

// minProbeLines valid lines prove that a port carries slider data.
const minProbeLines = 2

// Run keeps reading from port until ctx is cancelled or the driver wedges.
// onValues and onStatus are called from Run's goroutine.
func (r Runner) Run(ctx context.Context, port string, baud int, onValues func([]int), onStatus func(Status)) {
	r.defaults()
	failures := 0
	var lastErr error

	defer func() {
		if !errors.Is(lastErr, ErrWedged) {
			onStatus(Status{State: Disconnected, Port: port})
		}
	}()

	for ctx.Err() == nil {
		onStatus(Status{State: Connecting, Port: port})

		var conn io.ReadCloser
		var err error
		changed := false
		// A port that opened but stayed silent may now be a different
		// device: look elsewhere first.
		if r.AutoDetect && errors.Is(lastErr, ErrNoData) {
			if p, c := r.detect(ctx, port, baud); c != nil {
				r.Log.Info("board found on another port", "old", port, "new", p)
				port, conn, changed = p, c, true
			}
		}
		if conn == nil {
			conn, err = r.open(port, baud)
			if err != nil && r.AutoDetect {
				if p, c := r.detect(ctx, port, baud); c != nil {
					r.Log.Info("board found on another port", "old", port, "new", p)
					port, conn, err, changed = p, c, nil, true
				}
			}
		}

		if err == nil {
			r.Log.Info("serial port opened", "port", port, "baud", baud)
			onStatus(Status{State: Connected, Port: port, PortChanged: changed})
			var gotData bool
			gotData, err = r.readLines(ctx, conn, onValues)
			if errors.Is(err, ErrWedged) {
				lastErr = err
				r.Log.Error("serial driver wedged", "port", port)
				onStatus(Status{State: Wedged, Port: port, Err: err})
				return
			}
			if ctx.Err() != nil {
				r.Log.Info("serial port closed", "port", port)
				return
			}
			if gotData {
				failures = 0 // it worked for a while: this is a fresh outage
			}
		}

		failures++
		lastErr = err
		r.Log.Warn("serial port unavailable", "port", port, "error", err, "failures", failures)

		if failures < r.GiveUpAfter {
			onStatus(Status{State: Retrying, Port: port, Err: err})
			if !sleep(ctx, r.RetryDelay) {
				return
			}
			continue
		}

		onStatus(Status{State: WaitingForBoard, Port: port, Err: err})
		if !r.waitForBoard(ctx) {
			return
		}
	}
}

// open opens port, translating "does not exist" into ErrNotFound.
// (The OS port list is not consulted: on Linux, stable symlinks such as
// /dev/serial/by-id/... are valid ports but are not listed.)
func (r *Runner) open(port string, baud int) (io.ReadCloser, error) {
	conn, err := r.Open(port, baud)
	// Windows reports PortNotFound; Linux returns the raw "no such file" error.
	var pe *serial.PortError
	if errors.As(err, &pe) && pe.Code() == serial.PortNotFound || errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", port, ErrNotFound)
	}
	return conn, err
}

// waitForBoard returns when a new port appears or SlowRetry elapses
// (false if ctx ended).
func (r *Runner) waitForBoard(ctx context.Context) bool {
	before := r.portNames()
	deadline := time.Now().Add(r.SlowRetry)
	for time.Now().Before(deadline) {
		if !sleep(ctx, r.PollInterval) {
			return false
		}
		now := r.portNames()
		for name := range now {
			if !before[name] {
				r.Log.Info("serial port appeared", "port", name)
				// give the OS a moment to finish setting the device up
				return sleep(ctx, 500*time.Millisecond)
			}
		}
		before = now // a port that vanished and came back counts as new next time
	}
	return true
}

func (r *Runner) portNames() map[string]bool {
	ports, _ := r.List()
	names := make(map[string]bool, len(ports))
	for _, p := range ports {
		names[p.Name] = true
	}
	return names
}

// detect listens on other USB serial ports for slider data. It returns the
// first port that delivers valid lines, still open, so the board is not
// reset a second time by reopening it.
func (r *Runner) detect(ctx context.Context, skip string, baud int) (string, io.ReadCloser) {
	ports, err := r.List()
	if err != nil {
		return "", nil
	}
	for _, p := range ports {
		if p.Name == skip || !p.USB || ctx.Err() != nil {
			continue
		}
		conn, err := r.Open(p.Name, baud)
		if err != nil {
			continue // busy or not a serial device
		}
		if probed := r.probe(ctx, conn); probed != nil {
			return p.Name, probed
		}
	}
	return "", nil
}

// probe reads conn for up to ProbeTime. If it carries slider lines it
// returns a reader that replays any buffered data; otherwise it closes conn.
func (r *Runner) probe(ctx context.Context, conn io.ReadCloser) io.ReadCloser {
	br := bufio.NewReaderSize(conn, maxLineLength)
	found := make(chan bool, 1)
	go func() {
		n := 0
		for {
			line, err := br.ReadSlice('\n')
			if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
				found <- false
				return
			}
			if _, ok := ParseLine(line); ok {
				if n++; n >= minProbeLines {
					found <- true
					return
				}
			}
		}
	}()

	select {
	case ok := <-found:
		if ok {
			return readCloser{br, conn}
		}
	case <-time.After(r.ProbeTime):
	case <-ctx.Done():
	}
	conn.Close()
	return nil
}

type readCloser struct {
	io.Reader
	io.Closer
}

// readLines reads until an error, ctx ends, or StallTimeout passes without
// a valid line. It always closes conn and reports whether any valid line
// arrived. If the reader does not stop within CloseTimeout after closing,
// it returns ErrWedged.
func (r *Runner) readLines(ctx context.Context, conn io.ReadCloser, onValues func([]int)) (gotData bool, err error) {
	var last atomic.Int64 // unix nanos of the last valid line
	var any atomic.Bool
	last.Store(time.Now().UnixNano())

	done := make(chan error, 1)
	go func() {
		br := bufio.NewReaderSize(conn, maxLineLength)
		discarding := false
		for {
			line, err := br.ReadSlice('\n')
			switch {
			case errors.Is(err, bufio.ErrBufferFull):
				discarding = true // overlong line: drop it up to the next newline
				continue
			case err != nil:
				if err == io.EOF {
					err = errors.New("port closed by device")
				}
				done <- err
				return
			}
			if discarding {
				discarding = false
				continue
			}
			if values, ok := ParseLine(line); ok {
				last.Store(time.Now().UnixNano())
				any.Store(true)
				onValues(values)
			}
		}
	}()

	tick := time.NewTicker(min(r.StallTimeout/4, 500*time.Millisecond))
	defer tick.Stop()
	var reason error
loop:
	for {
		select {
		case err := <-done:
			conn.Close()
			return any.Load(), err
		case <-ctx.Done():
			reason = ctx.Err()
			break loop
		case <-tick.C:
			if time.Since(time.Unix(0, last.Load())) > r.StallTimeout {
				reason = ErrNoData
				break loop
			}
		}
	}

	// Closing the port is the portable way to unblock a pending read.
	conn.Close()
	select {
	case <-done:
		return any.Load(), reason
	case <-time.After(r.CloseTimeout):
		return any.Load(), ErrWedged
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
