package serialio

import (
	"strconv"
	"strings"
	"time"
)

// Noise is measured as the spread (max - min) of a block of consecutive
// readings. The smallest spread among the recent blocks is the noise floor:
// a slider is at rest most of the time, so this ignores deliberate movement.
const (
	noiseBlock  = 25 // readings per block (~0.25 s at the sketch's 100 lines/s)
	noiseBlocks = 12 // blocks remembered (~3 s)
	movingFor   = 700 * time.Millisecond
)

// Noise ratings, from the resting spread of raw readings (0..1023 scale).
const (
	NoiseUnknown = iota // not enough readings yet
	NoiseSteady         // spread <= 4   (< 0.5%)
	NoiseSlight         // spread <= 15  (< 1.5%)
	NoiseShaky          // anything more
)

// RateNoise classifies a noise spread.
func RateNoise(spread int) int {
	switch {
	case spread < 0:
		return NoiseUnknown
	case spread <= 4:
		return NoiseSteady
	case spread <= 15:
		return NoiseSlight
	default:
		return NoiseShaky
	}
}

type noiseTracker struct {
	min, max, n int
	spreads     []int
}

func (t *noiseTracker) add(v int) {
	if t.n == 0 || v < t.min {
		t.min = v
	}
	if t.n == 0 || v > t.max {
		t.max = v
	}
	t.n++
	if t.n == noiseBlock {
		t.spreads = append(t.spreads, t.max-t.min)
		if len(t.spreads) > noiseBlocks {
			t.spreads = t.spreads[1:]
		}
		t.n = 0
	}
}

// spread returns the noise floor, or -1 before the first full block.
func (t *noiseTracker) spread() int {
	if len(t.spreads) == 0 {
		return -1
	}
	m := t.spreads[0]
	for _, s := range t.spreads[1:] {
		m = min(m, s)
	}
	return m
}

// InputInfo describes one input as seen on the serial port.
type InputInfo struct {
	Raw         int     // last raw reading, 0..1023
	Smoothed    int     // after smoothing, 0..1023
	Level       float32 // value applied to the volume, 0..1 (-1 if none yet)
	RawNoise    int     // noise spread of raw readings (-1 = not measured yet)
	SmoothNoise int     // noise spread after smoothing (-1 = not measured yet)
	Moving      bool    // moved in the last moment
}

// Inputs is a snapshot of everything arriving on the serial port.
type Inputs struct {
	Line   string  // the last line as the board sent it, e.g. "1023|512|0"
	Rate   float64 // lines per second
	Inputs []InputInfo
}

// Monitor collects statistics about incoming readings for display.
// It is not safe for concurrent use.
type Monitor struct {
	raw, smooth []noiseTracker
	movedAt     []time.Time
	lastRaw     []int
	lastSmooth  []int

	lines     int
	rateStart time.Time
	rate      float64
}

// Reset forgets all statistics.
func (m *Monitor) Reset() { *m = Monitor{} }

// Observe records one reading. moves are the sliders the filter reported as
// changed; initial reports (after connecting or a settings change) don't
// count as movement.
func (m *Monitor) Observe(now time.Time, raw, smoothed []int, moves []Move) {
	if len(raw) != len(m.raw) {
		m.raw = make([]noiseTracker, len(raw))
		m.smooth = make([]noiseTracker, len(raw))
		m.movedAt = make([]time.Time, len(raw))
	}
	for i := range raw {
		m.raw[i].add(raw[i])
		m.smooth[i].add(smoothed[i])
	}
	for _, mv := range moves {
		if !mv.Initial && mv.Slider < len(m.movedAt) {
			m.movedAt[mv.Slider] = now
		}
	}
	m.lastRaw = append(m.lastRaw[:0], raw...)
	m.lastSmooth = append(m.lastSmooth[:0], smoothed...)

	if m.rateStart.IsZero() {
		m.rateStart = now
	}
	m.lines++
	if d := now.Sub(m.rateStart); d >= time.Second {
		m.rate = float64(m.lines) / d.Seconds()
		m.lines, m.rateStart = 0, now
	}
}

// Snapshot returns the current statistics. levels are the applied volumes.
func (m *Monitor) Snapshot(now time.Time, levels []float32) Inputs {
	out := Inputs{Rate: m.rate, Inputs: make([]InputInfo, len(m.lastRaw))}
	parts := make([]string, len(m.lastRaw))
	for i, v := range m.lastRaw {
		parts[i] = strconv.Itoa(v)
		info := InputInfo{
			Raw:         v,
			Smoothed:    m.lastSmooth[i],
			Level:       -1,
			RawNoise:    m.raw[i].spread(),
			SmoothNoise: m.smooth[i].spread(),
			Moving:      !m.movedAt[i].IsZero() && now.Sub(m.movedAt[i]) < movingFor,
		}
		if i < len(levels) {
			info.Level = levels[i]
		}
		out.Inputs[i] = info
	}
	out.Line = strings.Join(parts, "|")
	return out
}
