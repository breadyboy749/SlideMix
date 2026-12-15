//go:build !windows && !linux

package audio

// LockThread is a no-op on unsupported platforms.
func LockThread() (unlock func(), err error) { return func() {}, nil }

// ForegroundProcessNames is only implemented on Windows.
func ForegroundProcessNames() []string { return nil }

// New always fails on unsupported platforms.
func New() (Backend, error) { return nil, ErrUnsupported }
