//go:build linux

package audio

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestPulseIntegration talks to a real PulseAudio/PipeWire server. It is
// skipped when none is running; CI starts one with a virtual null sink.
func TestPulseIntegration(t *testing.T) {
	b, err := New()
	if err != nil {
		if os.Getenv("SLIDEMIX_REQUIRE_AUDIO") != "" {
			t.Fatalf("no sound server: %v", err)
		}
		t.Skipf("no sound server: %v", err)
	}
	defer b.Close()

	sessions, err := b.Sessions()
	if err != nil {
		t.Fatalf("Sessions: %v", err)
	}

	var master Session
	for _, s := range sessions {
		t.Logf("session %q kind=%d", s.Key(), s.Kind())
		if s.Key() == KeyMaster {
			master = s
		}
	}
	if master == nil {
		t.Fatal("no master session")
	}

	for _, want := range []float32{0.42, 1, 0} {
		if err := master.SetVolume(want); err != nil {
			t.Fatalf("SetVolume(%v): %v", want, err)
		}
		if got := pactlVolume(t); got >= 0 && abs(got-want) > 0.011 {
			t.Fatalf("server volume = %v, want %v", got, want)
		}
	}

	// A second snapshot must work on the same connection.
	if _, err := b.Sessions(); err != nil {
		t.Fatalf("second Sessions: %v", err)
	}

	t.Run("app stream", func(t *testing.T) { testAppStream(t, b) })
}

// testAppStream plays silence with pacat and controls it as an app session.
func testAppStream(t *testing.T, b Backend) {
	if _, err := exec.LookPath("pacat"); err != nil {
		t.Skip("pacat not installed")
	}
	player := exec.Command("pacat", "--playback", "/dev/zero")
	if err := player.Start(); err != nil {
		t.Fatalf("start pacat: %v", err)
	}
	defer func() { player.Process.Kill(); player.Wait() }()

	var app Session
	for i := 0; i < 50 && app == nil; i++ {
		time.Sleep(100 * time.Millisecond)
		sessions, err := b.Sessions()
		if err != nil {
			t.Fatalf("Sessions: %v", err)
		}
		for _, s := range sessions {
			if s.Kind() == KindApp && s.Key() == "pacat" {
				app = s
			}
		}
	}
	if app == nil {
		t.Fatal("pacat stream not found")
	}
	if err := app.SetVolume(0.3); err != nil {
		t.Fatalf("SetVolume: %v", err)
	}
	out, err := exec.Command("pactl", "list", "sink-inputs").Output()
	if err != nil {
		t.Fatalf("pactl: %v", err)
	}
	if !strings.Contains(string(out), "/  30% /") {
		t.Fatalf("stream volume not 30%%:\n%s", out)
	}
}

// pactlVolume reads the default sink volume through pactl, or -1 if unavailable.
func pactlVolume(t *testing.T) float32 {
	out, err := exec.Command("pactl", "get-sink-volume", "@DEFAULT_SINK@").Output()
	if err != nil {
		return -1
	}
	// "Volume: front-left: 27525 /  42% / ..."
	fields := strings.Fields(string(out))
	for i, f := range fields {
		if strings.HasSuffix(f, "%") && i > 0 {
			var pct int
			for _, c := range strings.TrimSuffix(f, "%") {
				pct = pct*10 + int(c-'0')
			}
			return float32(pct) / 100
		}
	}
	t.Logf("could not parse pactl output: %q", out)
	return -1
}

func abs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
