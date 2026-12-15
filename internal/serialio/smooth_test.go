package serialio

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func TestSmoothOffIsPassThrough(t *testing.T) {
	s := NewSmoother(SmoothOff)
	for _, v := range []int{0, 900, 3, 1023, 512} {
		if got := s.Process([]int{v})[0]; got != v {
			t.Fatalf("off changed %d to %d", v, got)
		}
	}
}

func TestSmoothRemovesSpikes(t *testing.T) {
	tests := []struct {
		level string
		spike int // consecutive spike readings that must be ignored
	}{
		{SmoothLight, 2},
		{SmoothStrong, 3},
	}
	for _, tt := range tests {
		s := NewSmoother(tt.level)
		for i := 0; i < 20; i++ {
			s.Process([]int{500})
		}
		for i := 0; i < tt.spike; i++ {
			if got := s.Process([]int{1000})[0]; got != 500 {
				t.Fatalf("%s: spike leaked through: %d", tt.level, got)
			}
		}
		if got := s.Process([]int{500})[0]; got != 500 {
			t.Fatalf("%s: after spike: %d", tt.level, got)
		}
	}
}

func TestSmoothFollowsRealMoves(t *testing.T) {
	for _, level := range []string{SmoothLight, SmoothStrong} {
		s := NewSmoother(level)
		s.Process([]int{100})
		var got int
		for i := 0; i < 50; i++ { // 0.5 s at 100 readings/s
			got = s.Process([]int{700})[0]
		}
		if got < 695 || got > 705 {
			t.Fatalf("%s did not settle at 700 within 0.5 s: %d", level, got)
		}
	}
}

func TestSmoothSnapsToEnds(t *testing.T) {
	s := NewSmoother(SmoothStrong)
	var got int
	for i := 0; i < 60; i++ {
		got = s.Process([]int{1012})[0] // a slider that tops out short of 1023
	}
	if got != MaxRaw {
		t.Fatalf("top end = %d, want %d", got, MaxRaw)
	}
	for i := 0; i < 60; i++ {
		got = s.Process([]int{9})[0]
	}
	if got != 0 {
		t.Fatalf("bottom end = %d, want 0", got)
	}
}

// shaky simulates a cheap slider resting at v: ±noise jitter plus an
// occasional large spike.
func shaky(r *rand.Rand, v, noise int) int {
	x := v + r.IntN(2*noise+1) - noise
	if r.IntN(25) == 0 {
		x += 300 // spike
	}
	return max(0, min(MaxRaw, x))
}

// TestSmoothingStopsVolumeFlicker counts volume changes a resting but shaky
// slider would cause: smoothing must reduce them to (almost) none.
func TestSmoothingStopsVolumeFlicker(t *testing.T) {
	changes := map[string]int{}
	for _, level := range []string{SmoothOff, SmoothLight, SmoothStrong} {
		r := rand.New(rand.NewPCG(1, 2))
		f := Filter{Threshold: Threshold("default"), Smoothing: level}
		f.Process([]int{500})
		for i := 0; i < 1000; i++ { // 10 s
			changes[level] += len(f.Process([]int{shaky(r, 500, 12)}))
		}
	}
	t.Logf("volume changes in 10 s at rest: %v", changes)
	if changes[SmoothOff] < 20 {
		t.Fatalf("test signal is not shaky enough: %v", changes)
	}
	if changes[SmoothLight] > 2 || changes[SmoothStrong] > 2 {
		t.Fatalf("smoothing still flickers: %v", changes)
	}
}

func TestFilterInitialFlag(t *testing.T) {
	f := Filter{Threshold: Threshold("default")}
	for _, m := range f.Process([]int{100, 900}) {
		if !m.Initial {
			t.Fatal("first report not marked initial")
		}
	}
	if m := f.Process([]int{500, 900}); len(m) != 1 || m[0].Initial {
		t.Fatalf("real move marked initial: %v", m)
	}
	f.Reset()
	for _, m := range f.Process([]int{500, 900}) {
		if !m.Initial {
			t.Fatal("report after Reset not marked initial")
		}
	}
}

func TestMonitor(t *testing.T) {
	var m Monitor
	f := Filter{Threshold: Threshold("default"), Smoothing: SmoothStrong}
	r := rand.New(rand.NewPCG(3, 4))
	now := time.Unix(0, 0)

	// input 0 steady, input 1 very noisy; 3 s at 100 lines/s
	for i := 0; i < 300; i++ {
		raw := []int{400, shaky(r, 600, 20)}
		moves := f.Process(raw)
		m.Observe(now, raw, f.Smoothed(), moves)
		now = now.Add(10 * time.Millisecond)
	}
	snap := m.Snapshot(now, f.Levels())
	if len(snap.Inputs) != 2 {
		t.Fatalf("inputs = %d", len(snap.Inputs))
	}
	if snap.Rate < 95 || snap.Rate > 105 {
		t.Fatalf("rate = %v", snap.Rate)
	}
	if got := RateNoise(snap.Inputs[0].RawNoise); got != NoiseSteady {
		t.Fatalf("steady input rated %d (spread %d)", got, snap.Inputs[0].RawNoise)
	}
	if got := RateNoise(snap.Inputs[1].RawNoise); got != NoiseShaky {
		t.Fatalf("noisy input rated %d (spread %d)", got, snap.Inputs[1].RawNoise)
	}
	if snap.Inputs[1].SmoothNoise >= snap.Inputs[1].RawNoise {
		t.Fatalf("smoothing did not reduce noise: %+v", snap.Inputs[1])
	}
	if snap.Inputs[0].Moving || snap.Inputs[1].Moving {
		t.Fatalf("resting inputs reported as moving: %+v", snap.Inputs)
	}

	// now move input 0
	for i := 0; i < 20; i++ {
		raw := []int{400 + i*30, shaky(r, 600, 20)} // input 1 stays noisy but untouched
		m.Observe(now, raw, f.Smoothed(), f.Process(raw))
		now = now.Add(10 * time.Millisecond)
	}
	snap = m.Snapshot(now, f.Levels())
	if !snap.Inputs[0].Moving || snap.Inputs[1].Moving {
		t.Fatalf("moving flags wrong: %+v", snap.Inputs)
	}
	if !strings.HasPrefix(snap.Line, "970|") {
		t.Fatalf("line = %q", snap.Line)
	}

	if m.Snapshot(now.Add(time.Second), nil).Inputs[0].Moving {
		t.Fatal("still moving a second later")
	}
}

// A slider gliding to a new position (as smoothing makes it) must end up at
// exactly that position, not stop within the noise threshold of it.
func TestFilterSettlesExactly(t *testing.T) {
	for _, level := range []string{SmoothOff, SmoothLight, SmoothStrong} {
		f := Filter{Threshold: Threshold("high"), Smoothing: level}
		f.Process([]int{256})
		var last float32
		for i := 0; i < 100; i++ {
			for _, m := range f.Process([]int{768}) {
				last = m.Value
			}
		}
		if last != 0.75 {
			t.Fatalf("%s: settled at %v, want 0.75", level, last)
		}
		// once settled, holding still produces no further changes
		for i := 0; i < 100; i++ {
			if m := f.Process([]int{768}); len(m) != 0 {
				t.Fatalf("%s: change while resting: %v", level, m)
			}
		}
	}
}
