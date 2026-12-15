package serialio

import (
	"math"
	"slices"
)

// Smoothing levels for shaky or imprecise hardware.
const (
	SmoothOff    = "off"
	SmoothLight  = "light"
	SmoothStrong = "strong"
)

// smoothParams tune the three stages applied to every input:
//
//  1. a median over the last `median` readings, which throws away short
//     spikes (a loose wire or electrical noise producing one odd value);
//  2. an exponential moving average with weight `alpha` for the newest
//     reading, which calms constant wobble;
//  3. edge snapping: readings within `edge` of 0 or 1023 become exactly 0 or
//     1023, so sliders that never quite reach their ends still hit 0%/100%.
type smoothParams struct {
	median int
	alpha  float64
	edge   int
}

func paramsFor(level string) smoothParams {
	switch level {
	case SmoothLight: // ~40 ms lag; ignores bursts of up to 2 bad readings
		return smoothParams{median: 5, alpha: 0.5, edge: 6}
	case SmoothStrong: // ~100 ms lag; ignores bursts of up to 3 bad readings
		return smoothParams{median: 7, alpha: 0.25, edge: 14}
	default:
		return smoothParams{median: 1, alpha: 1, edge: 0}
	}
}

// Smoother cleans up raw 0..1023 readings. It is not safe for concurrent use.
type Smoother struct {
	level  string
	p      smoothParams
	hist   [][]int // recent readings per input (ring buffer, oldest first)
	ema    []float64
	output []int
}

// NewSmoother creates a smoother for the given level (SmoothOff, SmoothLight or SmoothStrong).
func NewSmoother(level string) *Smoother {
	return &Smoother{level: level, p: paramsFor(level)}
}

// Level returns the configured level.
func (s *Smoother) Level() string { return s.level }

// Reset forgets all history.
func (s *Smoother) Reset() {
	s.hist, s.ema, s.output = nil, nil, nil
}

// Process returns the smoothed readings. The returned slice is reused by the
// next call; copy it if you need to keep it.
func (s *Smoother) Process(raw []int) []int {
	if len(raw) != len(s.ema) {
		s.hist = make([][]int, len(raw))
		s.ema = make([]float64, len(raw))
		s.output = make([]int, len(raw))
		for i, v := range raw {
			s.ema[i] = float64(v) // start at the first reading, not at 0
		}
	}

	buf := make([]int, 0, s.p.median)
	for i, v := range raw {
		h := append(s.hist[i], v)
		if len(h) > s.p.median {
			h = h[len(h)-s.p.median:]
		}
		s.hist[i] = h

		buf = append(buf[:0], h...)
		slices.Sort(buf)
		med := buf[len(buf)/2]

		s.ema[i] += s.p.alpha * (float64(med) - s.ema[i])
		out := int(math.Round(s.ema[i]))

		switch {
		case out <= s.p.edge:
			out = 0
		case out >= MaxRaw-s.p.edge:
			out = MaxRaw
		}
		s.output[i] = out
	}
	return s.output
}
