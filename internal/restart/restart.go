// Package restart relaunches SlideMix, for the rare case where only a fresh
// process can recover (a serial driver that stopped responding).
//
// Automatic restarts are limited (MaxAuto per Window) so a persistent fault
// cannot turn into a restart loop. The history travels to the new process in
// an environment variable.
package restart

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	envHistory = "SLIDEMIX_AUTO_RESTARTS"
	// MaxAuto automatic restarts are allowed per Window.
	MaxAuto = 3
	Window  = 10 * time.Minute
)

// History returns the times of recent automatic restarts of this process chain.
func History() []time.Time { return parse(os.Getenv(envHistory)) }

// Allowed reports whether another automatic restart is allowed now.
func Allowed(history []time.Time, now time.Time) bool {
	return len(recent(history, now)) < MaxAuto
}

// Relaunch starts a new copy of this program with the same arguments. The
// caller should exit right after. automatic marks restarts that count
// towards the limit; restarts the user asked for do not.
func Relaunch(automatic bool) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find own executable: %w", err)
	}
	return RelaunchExe(exe, automatic)
}

// RelaunchExe is Relaunch with the program file given, for when the file
// was replaced by an update: what the OS reports as the running program may
// then be the old, renamed file.
func RelaunchExe(exe string, automatic bool) error {
	history := recent(History(), time.Now())
	if automatic {
		history = append(history, time.Now())
	}
	return start(exe, os.Args[1:], setEnv(os.Environ(), envHistory, format(history)))
}

func start(exe string, args, env []string) error {
	cmd := exec.Command(exe, args...)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start new instance: %w", err)
	}
	return cmd.Process.Release()
}

func recent(history []time.Time, now time.Time) []time.Time {
	var out []time.Time
	for _, t := range history {
		if now.Sub(t) < Window && !t.After(now) {
			out = append(out, t)
		}
	}
	return out
}

func parse(s string) []time.Time {
	var out []time.Time
	for _, f := range strings.Split(s, ",") {
		if n, err := strconv.ParseInt(strings.TrimSpace(f), 10, 64); err == nil && n > 0 {
			out = append(out, time.Unix(n, 0))
		}
	}
	return out
}

func format(history []time.Time) string {
	parts := make([]string, len(history))
	for i, t := range history {
		parts[i] = strconv.FormatInt(t.Unix(), 10)
	}
	return strings.Join(parts, ",")
}

func setEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return append(out, key+"="+value)
}
