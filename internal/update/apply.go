package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// MaxDownload is the largest release file accepted (releases are ~25 MB).
const MaxDownload = 256 << 20

// tempPrefix marks unfinished downloads next to the program.
const tempPrefix = ".slidemix-update-"

// ErrNotWritable means the program's folder can't be written (for example
// Program Files, or a system-wide install); the user has to update by hand.
var ErrNotWritable = errors.New("SlideMix's folder is not writable")

// Installer replaces the program at Exe with a release.
//
// There is only ever one copy: the new version takes the old one's place
// under the same path, so shortcuts, the Linux app-menu entry and autostart
// entries keep working, and nothing is left beside it.
type Installer struct {
	HTTP *http.Client // nil: no overall timeout (large file); ctx cancels
	Exe  string       // the program file to replace
	GOOS string
	// Verify runs the downloaded file and checks it reports version; nil
	// means RunVersion. It catches files that can't run on this system
	// (e.g. a too-old glibc) before anything is replaced.
	Verify func(ctx context.Context, path, version string) error
	// Progress, if set, is called during the download.
	Progress func(done, total int64)
}

// Install downloads rel, checks it and swaps it in. On error the old
// program is left untouched (or put back). The caller restarts SlideMix
// from Exe afterwards.
func (in *Installer) Install(ctx context.Context, rel Release) error {
	if len(rel.Asset.SHA256) != sha256.Size {
		return ErrNoChecksum
	}
	info, err := os.Stat(in.Exe)
	if err != nil {
		return err
	}
	dir := filepath.Dir(in.Exe)
	pattern := tempPrefix + "*"
	if in.GOOS == "windows" {
		pattern += ".exe" // so Windows will run it for the version check
	}
	tmp, err := os.CreateTemp(dir, pattern)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return fmt.Errorf("%w: %s", ErrNotWritable, dir)
		}
		return err
	}
	done := false
	defer func() {
		if !done {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()

	if err := in.download(ctx, rel.Asset, tmp); err != nil {
		return err
	}
	// Same permissions as the program being replaced, but always runnable
	// by its owner.
	if err := tmp.Chmod(info.Mode().Perm() | 0o700); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	verify := in.Verify
	if verify == nil {
		verify = RunVersion
	}
	if err := verify(ctx, tmp.Name(), rel.Version); err != nil {
		return fmt.Errorf("the downloaded %s does not run on this system: %w", rel.Version, err)
	}
	if err := swap(tmp.Name(), in.Exe, in.GOOS); err != nil {
		return err
	}
	done = true
	return nil
}

func (in *Installer) download(ctx context.Context, a Asset, f *os.File) error {
	if a.Size > MaxDownload {
		return fmt.Errorf("%s is larger than %d MiB", a.Name, MaxDownload>>20)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "SlideMix")
	client := in.HTTP
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", a.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: %s", a.Name, resp.Status)
	}

	total := a.Size
	if total <= 0 {
		total = resp.ContentLength
	}
	h := sha256.New()
	w := io.MultiWriter(f, h)
	var r io.Reader = io.LimitReader(resp.Body, MaxDownload+1)
	if in.Progress != nil {
		r = &progressReader{r: r, total: total, report: in.Progress}
	}
	n, err := io.Copy(w, r)
	if err != nil {
		return fmt.Errorf("download %s: %w", a.Name, err)
	}
	switch {
	case n > MaxDownload:
		return fmt.Errorf("%s is larger than %d MiB", a.Name, MaxDownload>>20)
	case a.Size > 0 && n != a.Size:
		return fmt.Errorf("download %s: got %d bytes, expected %d", a.Name, n, a.Size)
	case !bytes.Equal(h.Sum(nil), a.SHA256):
		return fmt.Errorf("download %s: checksum does not match; nothing was changed", a.Name)
	}
	return f.Sync()
}

// swap puts the file at src in place of dst.
//
// Linux replaces the directory entry in one step; the running process keeps
// its (now unnamed) old file until it exits. Windows can't overwrite a
// running .exe but can rename it, so the old one becomes dst+".old" (deleted
// by Cleanup in the next run) and is put back if the second rename fails.
func swap(src, dst, goos string) error {
	if goos != "windows" {
		return os.Rename(src, dst)
	}
	old := dst + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove leftover %s: %w", old, err)
	}
	if err := os.Rename(dst, old); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		if rerr := os.Rename(old, dst); rerr != nil {
			return fmt.Errorf("%w (and putting the old version back failed: %v)", err, rerr)
		}
		return err
	}
	return nil
}

// Cleanup removes what an update leaves next to exe: the previous version
// (exe+".old", Windows) and unfinished downloads from an interrupted
// update. Missing files are not an error.
func Cleanup(exe string) error {
	var errs []error
	remove := func(p string) {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	remove(exe + ".old")
	entries, err := os.ReadDir(filepath.Dir(exe))
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix) && e.Type().IsRegular() {
			remove(filepath.Join(filepath.Dir(exe), e.Name()))
		}
	}
	return errors.Join(errs...)
}

// CleanupSoon runs Cleanup until it succeeds or attempts run out: right
// after an update on Windows the previous process may still be exiting and
// holding exe+".old" open.
func CleanupSoon(ctx context.Context, exe string, attempts int, every time.Duration) error {
	var err error
	for i := 0; i < attempts; i++ {
		if err = Cleanup(exe); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(every):
		}
	}
	return err
}

// RunVersion runs `path -version` and checks it prints "slidemix <version>".
func RunVersion(ctx context.Context, path, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "-version").Output()
	if err != nil {
		return err
	}
	if got := strings.TrimSpace(string(out)); got != "slidemix "+version {
		return fmt.Errorf("it reports %q", got)
	}
	return nil
}

type progressReader struct {
	r      io.Reader
	done   int64
	total  int64
	report func(done, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	p.done += int64(n)
	p.report(p.done, p.total)
	return n, err
}
