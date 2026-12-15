//go:build windows

package audio

import (
	"os"
	"testing"
)

// TestWASAPISmoke exercises COM set-up and session enumeration. CI machines
// often have no audio device, in which case listing fails and the test is
// skipped unless SLIDEMIX_REQUIRE_AUDIO is set.
func TestWASAPISmoke(t *testing.T) {
	unlock, err := LockThread()
	if err != nil {
		t.Fatalf("LockThread: %v", err)
	}
	defer unlock()

	b, err := New()
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer b.Close()

	for round := 0; round < 3; round++ { // repeated snapshots must release cleanly
		sessions, err := b.Sessions()
		if err != nil {
			if os.Getenv("SLIDEMIX_REQUIRE_AUDIO") != "" {
				t.Fatalf("Sessions: %v", err)
			}
			t.Skipf("no audio device: %v", err)
		}
		if round == 0 {
			for _, s := range sessions {
				t.Logf("session %q kind=%d", s.Key(), s.Kind())
			}
		}
	}

	if names := ForegroundProcessNames(); names != nil {
		t.Logf("foreground: %v", names)
	}
}
