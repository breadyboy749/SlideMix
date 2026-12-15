// Package logging writes structured logs to a file in the config directory.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// maxSize is the size at which the log is rotated (one old copy is kept).
const maxSize = 2 << 20

// FileName is the log file's name inside the config directory.
const FileName = "slidemix.log"

// Open creates a logger that writes to dir/slidemix.log and to stderr.
// The returned closer flushes and closes the file.
func Open(dir string, verbose bool) (*slog.Logger, io.Closer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("create log directory: %w", err)
	}
	path := filepath.Join(dir, FileName)
	if info, err := os.Stat(path); err == nil && info.Size() > maxSize {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open log file: %w", err)
	}

	level := slog.LevelInfo
	if verbose {
		level = slog.LevelDebug
	}
	// The file comes first: a GUI build on Windows has no usable stderr, and
	// io.MultiWriter stops at the first writer that fails.
	w := io.MultiWriter(f, os.Stderr)
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level})), f, nil
}
