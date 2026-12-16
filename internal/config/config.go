// Package config loads, validates and saves SlideMix settings.
//
// Settings are stored as JSON in the user's configuration directory
// (for example %AppData%\SlideMix on Windows or ~/.config/slidemix on Linux).
// The file is written atomically so a crash never leaves a half-written file.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// Noise reduction levels. They control how far a slider must move before the
// new value is applied, which hides jitter from cheap potentiometers.
const (
	NoiseLow     = "low"
	NoiseDefault = "default"
	NoiseHigh    = "high"
)

// Smoothing levels for shaky hardware (see serialio.Smoother).
const (
	SmoothOff    = "off"
	SmoothLight  = "light"
	SmoothStrong = "strong"
)

// Limits that keep a damaged or hostile config file from exhausting memory.
const (
	MaxSliders          = 32
	MaxTargetsPerSlider = 32
	MaxTargetLength     = 260
	maxFileSize         = 1 << 20 // 1 MiB
	MinBaud             = 300
	MaxBaud             = 4_000_000
	maxVersionLength    = 64
)

// CommonBaudRates are offered in the GUI. Any value between MinBaud and
// MaxBaud is accepted from the file.
var CommonBaudRates = []int{9600, 19200, 38400, 57600, 115200}

// Config is the persisted application state.
type Config struct {
	// Port is the serial port name, e.g. "COM4" or "/dev/ttyUSB0".
	Port string `json:"port"`
	// Baud is the serial speed; it must match the Arduino sketch.
	Baud int `json:"baud"`
	// AutoConnect connects to Port on start-up and reconnects after unplugging.
	AutoConnect bool `json:"auto_connect"`
	// AutoDetect looks for the board on other USB serial ports when Port is
	// missing or silent (e.g. it came back as COM5 instead of COM3).
	AutoDetect bool `json:"auto_detect"`
	// Invert flips slider direction (top = 0%).
	Invert bool `json:"invert"`
	// NoiseReduction is one of NoiseLow, NoiseDefault or NoiseHigh.
	NoiseReduction string `json:"noise_reduction"`
	// Smoothing is one of SmoothOff, SmoothLight or SmoothStrong.
	Smoothing string `json:"smoothing"`
	// Sliders maps slider index to the audio targets it controls.
	Sliders [][]string `json:"sliders"`
	// CloseToTray hides the window instead of quitting when it is closed.
	CloseToTray bool `json:"close_to_tray"`
	// StartHidden starts with only the tray icon visible (needs CloseToTray).
	StartHidden bool `json:"start_hidden"`
	// CheckUpdates asks GitHub once a day whether a newer release exists.
	// Updates are only installed when the user clicks Update.
	CheckUpdates bool `json:"check_updates"`
	// SkippedVersion is a release the user chose not to be reminded of.
	SkippedVersion string `json:"skipped_version"`
}

// Default returns the settings used on first run.
func Default() Config {
	port := "COM3"
	if runtime.GOOS != "windows" {
		port = "/dev/ttyUSB0"
	}

	return Config{
		Port:           port,
		Baud:           9600,
		AutoConnect:    true,
		AutoDetect:     true,
		NoiseReduction: NoiseDefault,
		Smoothing:      SmoothLight,
		Sliders:        defaultSliders(),
		// Many Linux desktops (e.g. stock GNOME) have no tray area, and a
		// hidden window would then be unreachable, so this is Windows-only by default.
		CloseToTray:  runtime.GOOS == "windows",
		CheckUpdates: true,
	}
}

func defaultSliders() [][]string {
	if runtime.GOOS == "windows" {
		return [][]string{{"master"}, {"@current"}, {"@unmapped"}}
	}
	return [][]string{{"master"}, {"@unmapped"}, {"mic"}}
}

// Validate reports the first problem found in c, if any.
func (c *Config) Validate() error {
	if len(c.Port) > MaxTargetLength {
		return errors.New("port name is too long")
	}
	if c.Baud < MinBaud || c.Baud > MaxBaud {
		return fmt.Errorf("baud rate %d is outside %d..%d", c.Baud, MinBaud, MaxBaud)
	}
	switch c.NoiseReduction {
	case NoiseLow, NoiseDefault, NoiseHigh:
	default:
		return fmt.Errorf("noise_reduction must be %q, %q or %q", NoiseLow, NoiseDefault, NoiseHigh)
	}
	switch c.Smoothing {
	case SmoothOff, SmoothLight, SmoothStrong:
	default:
		return fmt.Errorf("smoothing must be %q, %q or %q", SmoothOff, SmoothLight, SmoothStrong)
	}
	if len(c.SkippedVersion) > maxVersionLength {
		return errors.New("skipped_version is too long")
	}
	if len(c.Sliders) > MaxSliders {
		return fmt.Errorf("at most %d sliders are supported", MaxSliders)
	}
	for i, targets := range c.Sliders {
		if len(targets) > MaxTargetsPerSlider {
			return fmt.Errorf("slider %d has more than %d targets", i+1, MaxTargetsPerSlider)
		}
		for _, t := range targets {
			if len(t) > MaxTargetLength {
				return fmt.Errorf("slider %d has a target longer than %d characters", i+1, MaxTargetLength)
			}
		}
	}
	return nil
}

// Normalize trims whitespace and drops empty or duplicate targets.
func (c *Config) Normalize() {
	c.Port = strings.TrimSpace(c.Port)
	c.SkippedVersion = strings.TrimSpace(c.SkippedVersion)
	for i, targets := range c.Sliders {
		c.Sliders[i] = CleanTargets(targets)
	}
	if c.NoiseReduction == "" {
		c.NoiseReduction = NoiseDefault
	}
	if c.Smoothing == "" {
		c.Smoothing = SmoothLight
	}
}

// CleanTargets trims, de-duplicates (case-insensitively) and drops empty targets.
func CleanTargets(targets []string) []string {
	out := make([]string, 0, len(targets))
	seen := make(map[string]bool, len(targets))
	for _, t := range targets {
		t = strings.TrimSpace(t)
		key := strings.ToLower(t)
		if t == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	return out
}

// Clone returns a deep copy, so callers can hand configs between goroutines.
func (c Config) Clone() Config {
	out := c
	out.Sliders = make([][]string, len(c.Sliders))
	for i, t := range c.Sliders {
		out.Sliders[i] = append([]string(nil), t...)
	}
	return out
}

// Dir returns the directory that holds the config and log files.
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find user config directory: %w", err)
	}
	name := "slidemix"
	if runtime.GOOS == "windows" {
		name = "SlideMix"
	}
	return filepath.Join(base, name), nil
}

// DefaultPath returns the full path of the config file.
func DefaultPath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads the config at path. A missing file yields Default() and no error.
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Default(), fmt.Errorf("open config: %w", err)
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return Default(), fmt.Errorf("read config: %w", err)
	}
	if len(data) > maxFileSize {
		return Default(), errors.New("config file is larger than 1 MiB")
	}

	// Start from defaults so fields missing from older files keep sane values.
	cfg := Default()
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default(), fmt.Errorf("parse config: %w", err)
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return Default(), fmt.Errorf("invalid config: %w", err)
	}
	return cfg, nil
}

// Save validates cfg and writes it to path atomically with owner-only permissions.
func Save(path string, cfg Config) error {
	cfg = cfg.Clone()
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid config: %w", err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return fmt.Errorf("set config permissions: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}
