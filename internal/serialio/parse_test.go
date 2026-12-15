package serialio

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseLine(t *testing.T) {
	tests := []struct {
		in   string
		want []int
		ok   bool
	}{
		{"1023|512|0\r\n", []int{1023, 512, 0}, true},
		{"5\n", []int{5}, true},
		{"0|0", []int{0, 0}, true},
		{"", nil, false},
		{"\r\n", nil, false},
		{"1024|5\r\n", nil, false},      // out of range
		{"4558|925|41\r\n", nil, false}, // garbled first line
		{"12||3\r\n", nil, false},
		{"|3\r\n", nil, false},
		{"3|\r\n", nil, false},
		{"1 2\r\n", nil, false},
		{"abc\r\n", nil, false},
		{"00001\r\n", nil, false}, // more than 4 digits
		{strings.Repeat("1|", MaxSliders) + "1", nil, false},
		{strings.TrimSuffix(strings.Repeat("1|", MaxSliders), "|"), repeat(1, MaxSliders), true},
	}
	for _, tt := range tests {
		got, ok := ParseLine([]byte(tt.in))
		if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseLine(%q) = %v, %v; want %v, %v", tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func repeat(v, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func FuzzParseLine(f *testing.F) {
	f.Add([]byte("1023|512|0\r\n"))
	f.Add([]byte("||"))
	f.Fuzz(func(t *testing.T, b []byte) {
		vals, ok := ParseLine(b)
		if !ok {
			return
		}
		if len(vals) == 0 || len(vals) > MaxSliders {
			t.Fatalf("bad slider count %d", len(vals))
		}
		for _, v := range vals {
			if v < 0 || v > MaxRaw {
				t.Fatalf("value out of range: %d", v)
			}
		}
	})
}

func TestFilterFirstReadingReportsAll(t *testing.T) {
	f := Filter{Threshold: Threshold("default")}
	moves := f.Process([]int{0, 512, 1023})
	want := []Move{{0, 0, true}, {1, 0.5, true}, {2, 1, true}}
	if !reflect.DeepEqual(moves, want) {
		t.Fatalf("got %v want %v", moves, want)
	}
}

func TestFilterSuppressesJitter(t *testing.T) {
	f := Filter{Threshold: Threshold("default")}
	f.Process([]int{512})
	if m := f.Process([]int{520}); len(m) != 0 { // < 2.5%
		t.Fatalf("jitter reported as move: %v", m)
	}
	if m := f.Process([]int{560}); len(m) != 1 { // ~4.7%
		t.Fatalf("real move not reported: %v", m)
	}
}

func TestFilterSnapsToEnds(t *testing.T) {
	f := Filter{Threshold: Threshold("high")}
	f.Process([]int{1010}) // 0.98
	m := f.Process([]int{1023})
	if len(m) != 1 || m[0].Value != 1 {
		t.Fatalf("did not snap to 100%%: %v", m)
	}
	if m := f.Process([]int{31}); len(m) != 1 || m[0].Value != 0.03 { // big move down to 3%
		t.Fatalf("setup move failed: %v", m)
	}
	m = f.Process([]int{0}) // only 3% away (< 3.5% threshold), but 0% must snap
	if len(m) != 1 || m[0].Value != 0 {
		t.Fatalf("did not snap to 0%%: %v", m)
	}
}

func TestFilterInvert(t *testing.T) {
	f := Filter{Invert: true, Threshold: Threshold("default")}
	m := f.Process([]int{0, 1023, 256})
	if m[0].Value != 1 || m[1].Value != 0 || m[2].Value != 0.75 {
		t.Fatalf("invert wrong: %v", m)
	}
}

func TestFilterSliderCountChange(t *testing.T) {
	f := Filter{Threshold: Threshold("default")}
	f.Process([]int{100, 200})
	if m := f.Process([]int{100, 200, 300}); len(m) != 3 {
		t.Fatalf("expected all sliders after count change, got %v", m)
	}
}

func TestThreshold(t *testing.T) {
	if Threshold("low") >= Threshold("default") || Threshold("default") >= Threshold("high") {
		t.Fatal("thresholds not ordered")
	}
	if Threshold("nonsense") != Threshold("default") {
		t.Fatal("unknown level should use default")
	}
}
