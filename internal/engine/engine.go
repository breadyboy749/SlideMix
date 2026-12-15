// Package engine wires the serial reader, the noise filter and the mixer
// together, and exposes a small, thread-safe API to the GUI.
package engine

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"slidemix/internal/config"
	"slidemix/internal/mixer"
	"slidemix/internal/serialio"
)

// Engine runs the slider-to-volume pipeline.
type Engine struct {
	log    *slog.Logger
	mixer  *mixer.Mixer
	runner serialio.Runner

	// OnLevels receives the current level of every slider after a change.
	// OnStatus receives serial connection changes. Both are called from
	// background goroutines and must not block for long. Set them before Start.
	OnLevels func(levels []float32)
	OnStatus func(serialio.Status)
	// OnInputs receives a live view of the raw serial input (for the
	// "identify sliders" monitor), at most InputsInterval apart.
	OnInputs func(serialio.Inputs)

	mu         sync.Mutex
	ctx        context.Context
	cfg        config.Config
	filter     serialio.Filter
	monitor    serialio.Monitor
	lastInputs time.Time
	stopSerial context.CancelFunc
	serialDone chan struct{}
}

// InputsInterval limits how often OnInputs is called (~15 times a second).
const InputsInterval = 66 * time.Millisecond

// New creates an engine. m may be nil to use the platform mixer; runner may
// be the zero value to use real serial ports.
func New(log *slog.Logger, cfg config.Config, m *mixer.Mixer, runner serialio.Runner) *Engine {
	if m == nil {
		m = mixer.New(log.With("component", "mixer"))
	}
	if runner.Log == nil {
		runner.Log = log.With("component", "serial")
	}
	e := &Engine{log: log, mixer: m, runner: runner, cfg: cfg.Clone()}
	e.applyFilterSettings()
	m.SetMapping(e.cfg.Sliders)
	return e
}

// Start runs the mixer and, if enabled, connects to the configured port.
// Everything stops when ctx is cancelled.
func (e *Engine) Start(ctx context.Context) {
	e.mu.Lock()
	e.ctx = ctx
	auto := e.cfg.AutoConnect && e.cfg.Port != ""
	e.mu.Unlock()

	go func() {
		if err := e.mixer.Run(ctx); err != nil {
			e.log.Error("audio mixer stopped", "error", err)
		}
	}()
	if auto {
		e.Connect()
	}
}

// Config returns a copy of the active configuration.
func (e *Engine) Config() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg.Clone()
}

// Apply activates a new configuration. If the port or speed changed while
// connected, the connection is re-opened.
func (e *Engine) Apply(cfg config.Config) {
	cfg = cfg.Clone()
	e.mu.Lock()
	old := e.cfg
	e.cfg = cfg
	e.applyFilterSettings()
	// Re-send every slider so the new mapping takes effect without moving them.
	e.filter.Reset()
	reconnect := e.stopSerial != nil && (old.Port != cfg.Port || old.Baud != cfg.Baud)
	e.mu.Unlock()

	e.mixer.SetMapping(cfg.Sliders)
	if reconnect {
		e.Disconnect()
		e.Connect()
	}
}

// applyFilterSettings must be called with e.mu held.
func (e *Engine) applyFilterSettings() {
	e.filter.Invert = e.cfg.Invert
	e.filter.Threshold = serialio.Threshold(e.cfg.NoiseReduction)
	e.filter.Smoothing = e.cfg.Smoothing
}

// Connected reports whether a connection (or reconnect loop) is active.
func (e *Engine) Connected() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stopSerial != nil
}

// Connect starts reading from the configured port. It returns immediately;
// progress is reported through OnStatus.
func (e *Engine) Connect() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.stopSerial != nil || e.ctx == nil {
		return
	}
	ctx, cancel := context.WithCancel(e.ctx)
	done := make(chan struct{})
	e.stopSerial, e.serialDone = cancel, done
	e.filter.ResetAll()
	e.monitor.Reset()
	port, baud := e.cfg.Port, e.cfg.Baud
	runner := e.runner
	runner.AutoDetect = e.cfg.AutoDetect

	go func() {
		defer close(done)
		runner.Run(ctx, port, baud, e.handleValues, e.handleStatus)
		// Run also returns on its own when the driver wedges: forget this
		// connection so Connected() is accurate and Connect() works again.
		e.mu.Lock()
		if e.serialDone == done {
			e.stopSerial, e.serialDone = nil, nil
		}
		e.mu.Unlock()
		cancel()
	}()
}

// Reconnect drops the current connection and starts a fresh one right away
// (for "Try again now").
func (e *Engine) Reconnect() {
	e.Disconnect()
	e.Connect()
}

// Disconnect closes the port and waits until reading has stopped.
func (e *Engine) Disconnect() {
	e.mu.Lock()
	cancel, done := e.stopSerial, e.serialDone
	e.stopSerial, e.serialDone = nil, nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
		<-done
	}
}

// SessionKeys lists the audio sessions currently available as targets.
func (e *Engine) SessionKeys(ctx context.Context) []string {
	return e.mixer.SessionKeys(ctx)
}

func (e *Engine) handleValues(raw []int) {
	now := time.Now()
	e.mu.Lock()
	moves := e.filter.Process(raw)
	levels := e.filter.Levels()
	e.monitor.Observe(now, raw, e.filter.Smoothed(), moves)
	var inputs *serialio.Inputs
	if e.OnInputs != nil && now.Sub(e.lastInputs) >= InputsInterval {
		snap := e.monitor.Snapshot(now, levels)
		inputs, e.lastInputs = &snap, now
	}
	e.mu.Unlock()

	if inputs != nil {
		e.OnInputs(*inputs)
	}
	if len(moves) == 0 {
		return
	}
	for _, mv := range moves {
		e.mixer.Move(mv.Slider, mv.Value)
	}
	if e.OnLevels != nil {
		e.OnLevels(slices.Clone(levels))
	}
}

func (e *Engine) handleStatus(s serialio.Status) {
	if s.PortChanged {
		// The board moved (e.g. COM3 -> COM5): adopt the new port so a
		// later Apply with the GUI's updated config does not reconnect.
		e.mu.Lock()
		e.cfg.Port = s.Port
		e.mu.Unlock()
	}
	if e.OnStatus != nil {
		e.OnStatus(s)
	}
}
