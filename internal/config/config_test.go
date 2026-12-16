package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestLoadMissingReturnsDefault(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Baud != 9600 || len(cfg.Sliders) == 0 {
		t.Fatalf("unexpected default config: %+v", cfg)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "config.json")
	in := Default()
	in.Port = " COM7 "
	in.Baud = 115200
	in.Invert = true
	in.NoiseReduction = NoiseHigh
	in.Smoothing = SmoothStrong
	in.Sliders = [][]string{{"master", " Master ", ""}, {"spotify.exe", "chrome.exe"}}
	in.CheckUpdates = false
	in.SkippedVersion = " v1.2.4 "

	if err := Save(path, in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	out, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if out.Port != "COM7" || out.Baud != 115200 || !out.Invert || out.NoiseReduction != NoiseHigh || out.Smoothing != SmoothStrong {
		t.Fatalf("fields not preserved: %+v", out)
	}
	if out.CheckUpdates || out.SkippedVersion != "v1.2.4" {
		t.Fatalf("update settings not preserved: %v %q", out.CheckUpdates, out.SkippedVersion)
	}
	if got := strings.Join(out.Sliders[0], ","); got != "master" {
		t.Fatalf("slider 0 not cleaned: %q", got)
	}
	if got := strings.Join(out.Sliders[1], ","); got != "spotify.exe,chrome.exe" {
		t.Fatalf("slider 1 changed: %q", got)
	}

	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("config permissions = %o, want 600", perm)
		}
	}
}

func TestLoadRejectsBadValues(t *testing.T) {
	cases := map[string]string{
		"bad json":   `{"baud":`,
		"bad baud":   `{"baud": 1}`,
		"bad noise":  `{"baud": 9600, "noise_reduction": "extreme"}`,
		"bad smooth": `{"baud": 9600, "smoothing": "max"}`,
		"long skip":  `{"baud": 9600, "skipped_version": "` + strings.Repeat("v", maxVersionLength+1) + `"}`,
		"too many":   `{"baud": 9600, "sliders": [` + strings.Repeat(`[],`, MaxSliders) + `[]]}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "c.json")
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if err == nil {
				t.Fatal("expected an error")
			}
			if cfg.Baud != Default().Baud {
				t.Fatal("expected defaults on error")
			}
		})
	}
}

func TestLoadRejectsHugeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, make([]byte, maxFileSize+10), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected size error")
	}
}

func TestSaveRejectsInvalid(t *testing.T) {
	cfg := Default()
	cfg.Baud = 0
	if err := Save(filepath.Join(t.TempDir(), "c.json"), cfg); err == nil {
		t.Fatal("expected validation error")
	}
}

func TestCloneIsDeep(t *testing.T) {
	a := Default()
	b := a.Clone()
	b.Sliders[0][0] = "changed"
	if a.Sliders[0][0] == "changed" {
		t.Fatal("Clone shares slider slices")
	}
}

func TestOlderFileWithoutSmoothingGetsDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte(`{"port":"COM3","baud":9600}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Smoothing != SmoothLight {
		t.Fatalf("smoothing = %q", cfg.Smoothing)
	}
	if !cfg.AutoDetect {
		t.Fatal("auto_detect should default to on for older files")
	}
}

func TestOlderFileWithoutUpdateSettingsGetsDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(path, []byte(`{"port":"COM3","baud":9600,"smoothing":"light"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.CheckUpdates {
		t.Fatal("check_updates should default to on for older files")
	}
	if cfg.SkippedVersion != "" {
		t.Fatalf("skipped_version = %q", cfg.SkippedVersion)
	}
}
