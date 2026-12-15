package restart

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAllowed(t *testing.T) {
	now := time.Unix(10_000, 0)
	ago := func(d time.Duration) time.Time { return now.Add(-d) }

	if !Allowed(nil, now) {
		t.Fatal("first restart refused")
	}
	if !Allowed([]time.Time{ago(time.Minute), ago(2 * time.Minute)}, now) {
		t.Fatal("third restart refused")
	}
	if Allowed([]time.Time{ago(time.Minute), ago(2 * time.Minute), ago(3 * time.Minute)}, now) {
		t.Fatal("fourth restart within the window allowed")
	}
	if !Allowed([]time.Time{ago(11 * time.Minute), ago(12 * time.Minute), ago(13 * time.Minute)}, now) {
		t.Fatal("old restarts still counted")
	}
}

func TestHistoryRoundTrip(t *testing.T) {
	in := []time.Time{time.Unix(100, 0), time.Unix(200, 0)}
	out := parse(format(in))
	if len(out) != 2 || !out[0].Equal(in[0]) || !out[1].Equal(in[1]) {
		t.Fatalf("got %v", out)
	}
	if len(parse("garbage,,-5,abc")) != 0 {
		t.Fatal("garbage parsed")
	}
}

func TestSetEnvReplaces(t *testing.T) {
	env := setEnv([]string{"A=1", envHistory + "=old", "B=2"}, envHistory, "new")
	n := 0
	for _, kv := range env {
		if kv == envHistory+"=new" {
			n++
		}
		if kv == envHistory+"=old" {
			t.Fatal("old value kept")
		}
	}
	if n != 1 || len(env) != 3 {
		t.Fatalf("env = %v", env)
	}
}

// TestStartLaunchesProcess runs this test binary as the "new instance".
func TestStartLaunchesProcess(t *testing.T) {
	if os.Getenv("RESTART_HELPER_OUT") != "" {
		return // we are the child; the parent checks the file
	}
	out := filepath.Join(t.TempDir(), "child")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := setEnv(os.Environ(), "RESTART_HELPER_OUT", out)
	env = setEnv(env, envHistory, "123")
	if err := start(exe, []string{"-test.run=^TestChildWritesFile$"}, env); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(out)
		if err == nil && string(data) == "123" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("child did not run or lost the history (%q, %v)", data, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestChildWritesFile(t *testing.T) {
	out := os.Getenv("RESTART_HELPER_OUT")
	if out == "" {
		t.Skip("only runs as a child of TestStartLaunchesProcess")
	}
	if err := os.WriteFile(out, []byte(os.Getenv(envHistory)), 0o600); err != nil {
		t.Fatal(err)
	}
}
