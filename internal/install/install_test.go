package install

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaultPaths(t *testing.T) {
	home := t.TempDir() // absolute on every OS
	abs := func(p ...string) string { return filepath.Join(append([]string{home}, p...)...) }

	got, err := DefaultPaths(env(nil), home)
	if err != nil {
		t.Fatal(err)
	}
	want := Paths{
		Bin:     abs(".local", "bin", "slidemix"),
		Icon:    abs(".local", "share", "icons", "hicolor", "512x512", "apps", "slidemix.png"),
		Desktop: abs(".local", "share", "applications", "slidemix.desktop"),
	}
	if got != want {
		t.Errorf("defaults: got %+v, want %+v", got, want)
	}

	got, err = DefaultPaths(env(map[string]string{
		"XDG_BIN_HOME":  abs("b"),
		"XDG_DATA_HOME": abs("d"),
	}), home)
	if err != nil {
		t.Fatal(err)
	}
	if got.Bin != abs("b", "slidemix") || got.Desktop != abs("d", "applications", "slidemix.desktop") {
		t.Errorf("XDG overrides ignored: %+v", got)
	}

	// The spec says relative values are invalid and must be ignored.
	got, _ = DefaultPaths(env(map[string]string{"XDG_BIN_HOME": "rel", "XDG_DATA_HOME": "rel"}), home)
	if got != want {
		t.Errorf("relative XDG values used: %+v", got)
	}

	if _, err := DefaultPaths(env(nil), ""); err == nil {
		t.Error("empty home accepted")
	}
}

func testPaths(t *testing.T) Paths {
	t.Helper()
	p, err := DefaultPaths(env(nil), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestInstallAndUninstall(t *testing.T) {
	p := testPaths(t)
	exe := filepath.Join(t.TempDir(), "slidemix-v1.2.3-linux")
	if err := os.WriteFile(exe, []byte("program v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	icon := []byte("png")

	if err := Install(exe, p, icon); err != nil {
		t.Fatal(err)
	}
	check := func(path string, want []byte, mode os.FileMode) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
		if runtime.GOOS != "windows" { // no Unix permission bits there
			if fi, _ := os.Stat(path); fi.Mode().Perm() != mode {
				t.Errorf("%s: mode %v, want %v", path, fi.Mode().Perm(), mode)
			}
		}
	}
	entry, _ := DesktopEntry(p.Bin, p.Icon)
	check(p.Bin, []byte("program v1"), 0o755)
	check(p.Icon, icon, 0o644)
	check(p.Desktop, entry, 0o644)

	// Reinstalling a newer download replaces the program.
	if err := os.WriteFile(exe, []byte("program v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Install(exe, p, icon); err != nil {
		t.Fatal(err)
	}
	check(p.Bin, []byte("program v2"), 0o755)

	// Running -install from the installed copy keeps it as it is.
	if err := Install(p.Bin, p, icon); err != nil {
		t.Fatal(err)
	}
	check(p.Bin, []byte("program v2"), 0o755)

	// No temporary files are left behind.
	for _, dir := range []string{filepath.Dir(p.Bin), filepath.Dir(p.Icon), filepath.Dir(p.Desktop)} {
		names, _ := os.ReadDir(dir)
		if len(names) != 1 {
			t.Errorf("%s has %d entries, want 1", dir, len(names))
		}
	}

	if err := Uninstall(p); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p.Bin, p.Icon, p.Desktop} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Errorf("%s still exists (%v)", f, err)
		}
	}
	// Uninstalling twice is fine.
	if err := Uninstall(p); err != nil {
		t.Errorf("second uninstall: %v", err)
	}
}

func TestInstallMissingExecutable(t *testing.T) {
	p := testPaths(t)
	if err := Install(filepath.Join(t.TempDir(), "nope"), p, nil); err == nil {
		t.Fatal("missing executable accepted")
	}
	if _, err := os.Stat(p.Desktop); !os.IsNotExist(err) {
		t.Error("desktop entry written although the copy failed")
	}
}

func TestDesktopEntry(t *testing.T) {
	got, err := DesktopEntry("/home/u/.local/bin/slidemix", "/home/u/icon.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"[Desktop Entry]\n",
		"\nType=Application\n",
		"\nName=SlideMix\n",
		"\nExec=\"/home/u/.local/bin/slidemix\"\n",
		"\nTryExec=/home/u/.local/bin/slidemix\n",
		"\nIcon=/home/u/icon.png\n",
	} {
		if !strings.Contains(string(got), line) {
			t.Errorf("missing %q in\n%s", line, got)
		}
	}

	if _, err := DesktopEntry("/a\nExec=evil", "/i"); err == nil {
		t.Error("line break in path accepted")
	}
}

func TestQuoteExec(t *testing.T) {
	for in, want := range map[string]string{
		`/home/u/bin/slidemix`:   `"/home/u/bin/slidemix"`,
		`/home/my user/slidemix`: `"/home/my user/slidemix"`,
		`/a"b`:                   `"/a\\"b"`,
		"/a`b":                   "\"/a\\\\`b\"",
		`/a$b`:                   `"/a\\$b"`,
		`/a\b`:                   `"/a\\\\b"`,
		`/100%/x`:                `"/100%%/x"`,
	} {
		if got := quoteExec(in); got != want {
			t.Errorf("quoteExec(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestEscapeString(t *testing.T) {
	for in, want := range map[string]string{
		`/plain`:  `/plain`,
		`/a\b`:    `/a\\b`,
		"/a\tb":   `/a\tb`,
		" /x":     `\s/x`,
		"/a b c ": "/a b c ",
	} {
		if got := escapeString(in); got != want {
			t.Errorf("escapeString(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestGroupHint(t *testing.T) {
	plain := GroupHint("alice", false)
	if !strings.Contains(plain, "sudo usermod -aG dialout alice") || strings.Contains(plain, "/usr/lib/group") {
		t.Errorf("plain hint:\n%s", plain)
	}
	ostree := GroupHint("alice", true)
	if !strings.Contains(ostree, "/usr/lib/group") || !strings.Contains(ostree, "sudo usermod -aG dialout alice") {
		t.Errorf("ostree hint:\n%s", ostree)
	}
	if strings.Index(ostree, "/usr/lib/group") > strings.Index(ostree, "usermod") {
		t.Error("ostree hint must copy the group before usermod")
	}
}

func TestOnPath(t *testing.T) {
	sep := string(filepath.ListSeparator)
	dir := filepath.Join(string(filepath.Separator), "home", "u", "bin")
	if !OnPath(dir, "/usr/bin"+sep+dir+string(filepath.Separator)) {
		t.Error("trailing separator not matched")
	}
	if OnPath(dir, "/usr/bin"+sep+sep) {
		t.Error("false match")
	}
}
