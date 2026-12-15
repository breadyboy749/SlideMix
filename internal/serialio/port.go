package serialio

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"time"

	"go.bug.st/serial"
)

// State describes the serial connection.
type State int

// Connection states reported through Status.
const (
	Disconnected State = iota
	Connecting
	Connected
	Retrying // the port failed or vanished; a retry is scheduled
)

func (s State) String() string {
	switch s {
	case Connecting:
		return "connecting"
	case Connected:
		return "connected"
	case Retrying:
		return "retrying"
	default:
		return "disconnected"
	}
}

// Status is reported whenever the connection state changes.
type Status struct {
	State State
	Port  string
	Err   error // set for Retrying
}

// OpenFunc opens a serial port. It exists so tests can supply fake ports.
type OpenFunc func(port string, baud int) (io.ReadCloser, error)

// OpenPort opens a real serial port with 8N1 framing.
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

// maxLineLength bounds a single line; longer input is discarded as garbage.
const maxLineLength = 256

// Runner keeps a serial connection open, reconnecting after failures.
type Runner struct {
	Open       OpenFunc
	RetryDelay time.Duration
	Log        *slog.Logger
}

// Run connects to port and calls onValues for every well-formed line until
// ctx is cancelled. When the port fails it reports Retrying and tries again
// after RetryDelay. onValues and onStatus are called from Run's goroutine.
func (r Runner) Run(ctx context.Context, port string, baud int, onValues func([]int), onStatus func(Status)) {
	open := r.Open
	if open == nil {
		open = OpenPort
	}
	delay := r.RetryDelay
	if delay <= 0 {
		delay = 2 * time.Second
	}
	log := r.Log
	if log == nil {
		log = slog.Default()
	}

	defer onStatus(Status{State: Disconnected, Port: port})

	for ctx.Err() == nil {
		onStatus(Status{State: Connecting, Port: port})

		conn, err := open(port, baud)
		if err == nil {
			log.Info("serial port opened", "port", port, "baud", baud)
			onStatus(Status{State: Connected, Port: port})
			err = readLines(ctx, conn, onValues)
			if ctx.Err() != nil {
				log.Info("serial port closed", "port", port)
				return
			}
		}

		log.Warn("serial port unavailable", "port", port, "error", err)
		onStatus(Status{State: Retrying, Port: port, Err: err})

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

// readLines reads until an error occurs or ctx is cancelled; it always closes conn.
func readLines(ctx context.Context, conn io.ReadCloser, onValues func([]int)) error {
	// Closing the port is the portable way to unblock a pending Read.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer func() {
		if stop() {
			conn.Close()
		}
	}()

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
			return err
		}
		if discarding {
			discarding = false
			continue
		}
		if values, ok := ParseLine(line); ok {
			onValues(values)
		}
	}
}
