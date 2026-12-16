// Package install puts the running SlideMix binary into the user's home
// folder on Linux, with an app-menu entry and icon, so the release can ship
// as a single file. Nothing here needs root.
package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Paths says where the installed files go.
type Paths struct {
	Bin     string // the program, e.g. ~/.local/bin/slidemix
	Icon    string // e.g. ~/.local/share/icons/hicolor/512x512/apps/slidemix.png
	Desktop string // e.g. ~/.local/share/applications/slidemix.desktop
}

// DefaultPaths follows the XDG base-directory spec: $XDG_BIN_HOME and
// $XDG_DATA_HOME when set to absolute paths, otherwise ~/.local/bin and
// ~/.local/share.
func DefaultPaths(getenv func(string) string, home string) (Paths, error) {
	if home == "" {
		return Paths{}, errors.New("home folder is unknown")
	}
	dir := func(env, fallback string) string {
		if v := getenv(env); filepath.IsAbs(v) {
			return v
		}
		return filepath.Join(home, fallback)
	}
	bin := dir("XDG_BIN_HOME", filepath.Join(".local", "bin"))
	data := dir("XDG_DATA_HOME", filepath.Join(".local", "share"))
	return Paths{
		Bin:     filepath.Join(bin, "slidemix"),
		Icon:    filepath.Join(data, "icons", "hicolor", "512x512", "apps", "slidemix.png"),
		Desktop: filepath.Join(data, "applications", "slidemix.desktop"),
	}, nil
}

// Install copies the executable at exe to p.Bin and writes the icon and a
// desktop entry that starts p.Bin. Running it again updates the install,
// also while the installed copy is running.
func Install(exe string, p Paths, icon []byte) error {
	entry, err := DesktopEntry(p.Bin, p.Icon)
	if err != nil {
		return err
	}
	if err := copyExecutable(exe, p.Bin); err != nil {
		return err
	}
	if err := writeFile(p.Icon, icon, 0o644); err != nil {
		return err
	}
	return writeFile(p.Desktop, entry, 0o644)
}

// Uninstall removes what Install created. Settings and logs are kept.
// Files that are already gone are not an error.
func Uninstall(p Paths) error {
	var errs []error
	for _, f := range []string{p.Desktop, p.Icon, p.Bin} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// DesktopEntry returns a freedesktop.org desktop entry that starts bin.
// Absolute paths are used so the menu entry works even when the bin folder
// is not on PATH and without relying on an icon-theme cache.
func DesktopEntry(bin, icon string) ([]byte, error) {
	for _, s := range []string{bin, icon} {
		if strings.ContainsAny(s, "\n\r") {
			return nil, fmt.Errorf("path %q contains a line break", s)
		}
	}
	return []byte("[Desktop Entry]\n" +
		"Type=Application\n" +
		"Name=SlideMix\n" +
		"Comment=Control app volumes with physical sliders\n" +
		"Exec=" + quoteExec(bin) + "\n" +
		"TryExec=" + escapeString(bin) + "\n" +
		"Icon=" + escapeString(icon) + "\n" +
		"Terminal=false\n" +
		"Categories=AudioVideo;Audio;Mixer;\n" +
		"Keywords=volume;mixer;arduino;slider;\n"), nil
}

// quoteExec quotes one argument of an Exec key as the Desktop Entry spec
// requires: inside double quotes, `"`, "`", `$` and `\` are backslash-
// escaped; then the string-value escaping applies on top (so `\` becomes
// `\\`); `%` is doubled because it introduces field codes.
func quoteExec(arg string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range arg {
		switch r {
		case '"', '`', '$':
			b.WriteString(`\\`) // a backslash, string-escaped
			b.WriteRune(r)
		case '\\':
			b.WriteString(`\\\\`) // an escaped backslash, string-escaped
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// escapeString applies the spec's escaping for values of type string.
func escapeString(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\t", `\t`)
	if strings.HasPrefix(s, " ") {
		s = `\s` + s[1:]
	}
	return s
}

// copyExecutable copies src to dst through a temporary file and a rename,
// so a running copy at dst keeps working and dst is never half-written.
func copyExecutable(src, dst string) error {
	if same, err := sameFile(src, dst); err != nil {
		return err
	} else if same {
		return nil // already running the installed copy
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return atomicWrite(dst, 0o755, func(w io.Writer) error {
		_, err := io.Copy(w, in)
		return err
	})
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	return atomicWrite(path, mode, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

func atomicWrite(path string, mode os.FileMode, fill func(io.Writer) error) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if err := fill(tmp); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	ok = true
	return nil
}

func sameFile(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(ai, bi), nil
}
