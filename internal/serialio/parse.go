// Package serialio reads slider positions from the board over a serial port.
//
// The wire format is the one used by deej-compatible sketches: one line per
// reading, values 0..1023 separated by '|', terminated by "\n" or "\r\n",
// for example "1023|512|0\r\n".
package serialio

import (
	"math"
)

// MaxSliders bounds how many values a single line may carry.
const MaxSliders = 32

// MaxRaw is the largest value an Arduino 10-bit ADC produces.
const MaxRaw = 1023

// ParseLine parses one line (with or without its line ending) into raw values.
// It returns ok=false for anything that is not a well-formed reading, which
// commonly happens with the first, partially received line after connecting.
func ParseLine(line []byte) (values []int, ok bool) {
	// strip "\n" or "\r\n"
	if n := len(line); n > 0 && line[n-1] == '\n' {
		line = line[:n-1]
	}
	if n := len(line); n > 0 && line[n-1] == '\r' {
		line = line[:n-1]
	}
	if len(line) == 0 {
		return nil, false
	}

	values = make([]int, 0, 8)
	cur, digits := 0, 0
	for _, b := range line {
		switch {
		case b >= '0' && b <= '9':
			digits++
			if digits > 4 {
				return nil, false
			}
			cur = cur*10 + int(b-'0')
		case b == '|':
			if digits == 0 || cur > MaxRaw || len(values) == MaxSliders {
				return nil, false
			}
			values = append(values, cur)
			cur, digits = 0, 0
		default:
			return nil, false
		}
	}
	if digits == 0 || cur > MaxRaw || len(values) == MaxSliders {
		return nil, false
	}
	return append(values, cur), true
}

// Noise thresholds: the minimum change (as a 0..1 fraction) that counts as a move.
const (
	thresholdLow     = 0.015
	thresholdDefault = 0.025
	thresholdHigh    = 0.035
)

// Threshold converts a config noise level name to a movement threshold.
func Threshold(level string) float64 {
	switch level {
	case "low":
		return thresholdLow
	case "high":
		return thresholdHigh
	default:
		return thresholdDefault
	}
}

// Move is a slider that changed by a meaningful amount.
type Move struct {
	Slider int
	Value  float32 // 0.00 .. 1.00, two decimals of precision
	// Initial is set for the report sent after connecting, a change in the
	// number of sliders, or Reset; it does not mean the slider was touched.
	Initial bool
}

// Filter turns raw readings into Moves: it smooths them (see Smoother),
// then suppresses changes smaller than Threshold. It is not safe for
// concurrent use.
type Filter struct {
	Invert    bool
	Threshold float64
	Smoothing string // SmoothOff, SmoothLight or SmoothStrong

	smoother *Smoother
	smoothed []int
	last     []float32
	prev     []int  // previous smoothed reading per slider
	stable   []int  // how many readings in a row it has been unchanged
	chasing  []bool // a real move happened and has not settled yet
}

// settleReadings is how many identical readings in a row (~80 ms) make a
// value count as settled. After a real move, the settled value is applied
// exactly even if it is within Threshold of the current volume; without
// this, a slider that glides to its new position (as smoothing makes it do)
// would stop slightly short. A slider that was not moved is never chased, so
// noise on a resting slider cannot cause changes this way.
const settleReadings = 8

// Reset forgets the applied positions so the next reading reports every
// slider again (e.g. after the mapping changed). Smoothing history is kept.
func (f *Filter) Reset() { f.last = nil }

// ResetAll also forgets the smoothing history (e.g. after reconnecting).
func (f *Filter) ResetAll() {
	f.last = nil
	if f.smoother != nil {
		f.smoother.Reset()
	}
}

// Levels returns a copy of the last applied value of every slider.
func (f *Filter) Levels() []float32 { return append([]float32(nil), f.last...) }

// Smoothed returns a copy of the last smoothed readings (0..1023).
func (f *Filter) Smoothed() []int { return append([]int(nil), f.smoothed...) }

// Process returns the sliders that moved since the last applied value.
func (f *Filter) Process(raw []int) []Move {
	if f.smoother == nil || f.smoother.Level() != f.Smoothing {
		f.smoother = NewSmoother(f.Smoothing)
	}
	f.smoothed = append(f.smoothed[:0], f.smoother.Process(raw)...)

	initial := false
	if len(raw) != len(f.last) {
		// slider count changed (or first reading): report everything
		initial = true
		f.last = make([]float32, len(raw))
		for i := range f.last {
			f.last[i] = -1
		}
	}
	if len(raw) != len(f.prev) {
		f.prev = make([]int, len(raw))
		f.stable = make([]int, len(raw))
		f.chasing = make([]bool, len(raw))
	}

	var moves []Move
	for i, r := range f.smoothed {
		if r == f.prev[i] {
			f.stable[i]++
		} else {
			f.prev[i], f.stable[i] = r, 0
		}
		v := normalize(r)
		if f.Invert {
			v = round2(1 - v)
		}
		settled := f.stable[i] >= settleReadings
		switch {
		case significant(f.last[i], v, f.Threshold):
			f.chasing[i] = !initial && !settled
		case f.chasing[i] && settled:
			f.chasing[i] = false
			if v == f.last[i] {
				continue
			}
		default:
			continue
		}
		f.last[i] = v
		moves = append(moves, Move{Slider: i, Value: v, Initial: initial})
	}
	return moves
}

// normalize maps 0..1023 to 0.00..1.00, truncated to two decimals like deej.
func normalize(raw int) float32 {
	if raw <= 0 {
		return 0
	}
	if raw >= MaxRaw {
		return 1
	}
	return float32(math.Floor(float64(raw)/MaxRaw*100) / 100)
}

func round2(v float32) float32 {
	return float32(math.Round(float64(v)*100) / 100)
}

func significant(old, cur float32, threshold float64) bool {
	if math.Abs(float64(old-cur)) >= threshold {
		return true
	}
	// always let the ends snap exactly to 0% and 100%
	return (cur == 0 && old != 0) || (cur == 1 && old != 1)
}
