// Package audio controls volume through the operating system's mixer:
// WASAPI on Windows and the PulseAudio protocol on Linux (served natively by
// PulseAudio and by PipeWire's pipewire-pulse).
//
// A Backend and the Sessions it returns are NOT safe for concurrent use.
// On Windows they must also stay on the OS thread that created them; use
// them only from the single goroutine that calls LockThread.
package audio

import "errors"

// Well-known session keys.
const (
	KeyMaster = "master" // default output device
	KeyMic    = "mic"    // default input device
	KeySystem = "system" // Windows "System sounds"
)

// Kind tells what a session controls.
type Kind int

// Session kinds.
const (
	KindApp    Kind = iota // a program's playback stream
	KindMaster             // default output device (KeyMaster)
	KindMic                // default input device (KeyMic)
	KindSystem             // Windows system sounds (KeySystem)
	KindDevice             // a specific device, addressed by its name
)

// Session is one controllable volume.
type Session interface {
	// Key is the lower-case name used to match slider targets,
	// e.g. "master", "spotify.exe" or "speakers (realtek audio)".
	Key() string
	Kind() Kind
	SetVolume(v float32) error
}

// Backend enumerates sessions.
type Backend interface {
	// Sessions returns a fresh snapshot. Sessions from any earlier call
	// become invalid and must not be used again.
	Sessions() ([]Session, error)
	// Close releases all resources, including the last snapshot.
	Close() error
}

// ErrUnsupported is returned on platforms without an implementation.
var ErrUnsupported = errors.New("audio control is not supported on this platform")

func clamp(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
