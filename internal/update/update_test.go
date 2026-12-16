package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeGitHub serves /repos/o/r/releases/latest and the release files.
type fakeGitHub struct {
	srv      *httptest.Server
	release  ghRelease
	files    map[string][]byte
	status   int // for the API call; 0 means 200
	apiCalls atomic.Int32
}

func newFake(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{files: map[string][]byte{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/o/r/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		f.apiCalls.Add(1)
		if r.Header.Get("User-Agent") == "" {
			http.Error(w, "no user agent", http.StatusForbidden)
			return
		}
		if f.status != 0 {
			w.WriteHeader(f.status)
			return
		}
		json.NewEncoder(w).Encode(f.release)
	})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		data, ok := f.files[strings.TrimPrefix(r.URL.Path, "/download/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(data)
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func digest(b []byte) string {
	s := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(s[:])
}

// publish makes tag the latest release with one file per OS.
func (f *fakeGitHub) publish(tag string, linux, windows []byte) {
	f.release = ghRelease{TagName: tag, HTMLURL: "https://example.invalid/" + tag}
	for name, data := range map[string][]byte{
		"slidemix-" + tag + "-linux":       linux,
		"slidemix-" + tag + "-windows.exe": windows,
	} {
		f.files[name] = data
		f.release.Assets = append(f.release.Assets, ghAsset{
			Name: name, BrowserDownloadURL: f.srv.URL + "/download/" + name,
			Size: int64(len(data)), Digest: digest(data),
		})
	}
}

func (f *fakeGitHub) client(goos string) *Client {
	return &Client{HTTP: f.srv.Client(), API: f.srv.URL, Owner: "o", Repo: "r", GOOS: goos, UserAgent: "test"}
}

func TestParseAndCompareVersions(t *testing.T) {
	for _, bad := range []string{"", "dev", "ci-1a2b3c4", "1.2.3", "v1.2", "v1.2.3-rc1", "v1.2.3 ", "v01.2.3x"} {
		if _, ok := ParseVersion(bad); ok {
			t.Errorf("ParseVersion(%q) accepted", bad)
		}
	}
	v := func(s string) Version {
		t.Helper()
		x, ok := ParseVersion(s)
		if !ok {
			t.Fatalf("ParseVersion(%q) rejected", s)
		}
		return x
	}
	for _, c := range []struct {
		a, b  string
		newer bool
	}{
		{"v1.2.4", "v1.2.3", true},
		{"v1.10.0", "v1.9.9", true}, // numeric, not string, order
		{"v2.0.0", "v1.99.99", true},
		{"v1.2.3", "v1.2.3", false},
		{"v1.2.2", "v1.2.3", false},
		{"v0.9.0", "v1.0.0", false},
	} {
		if got := v(c.a).Newer(v(c.b)); got != c.newer {
			t.Errorf("%s newer than %s = %v, want %v", c.a, c.b, got, c.newer)
		}
	}
}

func TestCheck(t *testing.T) {
	f := newFake(t)
	f.publish("v1.2.4", []byte("linux v1.2.4"), []byte("windows v1.2.4"))
	ctx := context.Background()

	for _, goos := range []string{"linux", "windows"} {
		rel, ok, err := f.client(goos).Check(ctx, "v1.2.3")
		if err != nil || !ok {
			t.Fatalf("%s: Check = %v, %v", goos, ok, err)
		}
		want, _ := AssetName(goos, "v1.2.4")
		if rel.Version != "v1.2.4" || rel.Asset.Name != want || rel.PageURL == "" {
			t.Errorf("%s: got %+v", goos, rel)
		}
		if sum := sha256.Sum256(f.files[want]); string(rel.Asset.SHA256) != string(sum[:]) {
			t.Errorf("%s: wrong checksum", goos)
		}
	}

	for _, cur := range []string{"v1.2.4", "v1.3.0"} {
		if _, ok, err := f.client("linux").Check(ctx, cur); ok || err != nil {
			t.Errorf("current %s: Check = %v, %v; want no update", cur, ok, err)
		}
	}

	// Development and CI builds never ask GitHub.
	calls := f.apiCalls.Load()
	for _, cur := range []string{"dev", "ci-1a2b3c4"} {
		if _, _, err := f.client("linux").Check(ctx, cur); !errors.Is(err, ErrNotRelease) {
			t.Errorf("current %s: err = %v, want ErrNotRelease", cur, err)
		}
	}
	if f.apiCalls.Load() != calls {
		t.Error("a non-release build contacted GitHub")
	}

	if _, _, err := f.client("darwin").Check(ctx, "v1.0.0"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("darwin: err = %v, want ErrUnsupported", err)
	}
}

func TestLatestErrors(t *testing.T) {
	ctx := context.Background()
	f := newFake(t)

	f.status = http.StatusNotFound
	if _, err := f.client("linux").Latest(ctx); err == nil || !strings.Contains(err.Error(), "public") {
		t.Errorf("404: %v", err)
	}
	f.status = http.StatusForbidden // e.g. rate limited
	if _, err := f.client("linux").Latest(ctx); err == nil {
		t.Error("403 accepted")
	}
	f.status = 0

	f.publish("v1.2.4", []byte("l"), []byte("w"))
	f.release.Prerelease = true
	if _, err := f.client("linux").Latest(ctx); err == nil {
		t.Error("prerelease accepted")
	}

	f.publish("nightly", []byte("l"), []byte("w"))
	if _, err := f.client("linux").Latest(ctx); err == nil {
		t.Error("odd tag accepted")
	}

	f.publish("v1.2.4", []byte("l"), []byte("w"))
	f.release.Assets = f.release.Assets[:0]
	if _, err := f.client("linux").Latest(ctx); err == nil {
		t.Error("release without a file accepted")
	}

	f.publish("v1.2.4", []byte("l"), []byte("w"))
	for i := range f.release.Assets {
		f.release.Assets[i].BrowserDownloadURL = strings.Replace(f.release.Assets[i].BrowserDownloadURL, "https:", "http:", 1)
	}
	if _, err := f.client("linux").Latest(ctx); err == nil {
		t.Error("plain-http download link accepted")
	}
}

func TestChecksumSources(t *testing.T) {
	data := []byte("program")
	sum := sha256.Sum256(data)
	hexSum := hex.EncodeToString(sum[:])
	name := "slidemix-v1.2.4-linux"
	notes := "Downloads...\n\nSHA-256 checksums:\n```\n" +
		hexSum + "  " + name + "\n" +
		strings.Repeat("0", 64) + "  slidemix-v1.2.4-windows.exe\n```"

	// GitHub's digest only (notes don't list it).
	got, err := checksum(ghAsset{Name: name, Digest: "sha256:" + hexSum}, "")
	if err != nil || string(got) != string(sum[:]) {
		t.Errorf("digest only: %x, %v", got, err)
	}
	// Notes only (no digest, e.g. older GitHub data).
	got, err = checksum(ghAsset{Name: name}, notes)
	if err != nil || string(got) != string(sum[:]) {
		t.Errorf("notes only: %x, %v", got, err)
	}
	// Both, agreeing.
	if _, err := checksum(ghAsset{Name: name, Digest: "sha256:" + hexSum}, notes); err != nil {
		t.Errorf("both: %v", err)
	}
	// Both, disagreeing: refuse.
	other := sha256.Sum256([]byte("other"))
	if _, err := checksum(ghAsset{Name: name, Digest: "sha256:" + hex.EncodeToString(other[:])}, notes); err == nil {
		t.Error("conflicting checksums accepted")
	}
	// Neither.
	if _, err := checksum(ghAsset{Name: name}, "no sums here"); !errors.Is(err, ErrNoChecksum) {
		t.Errorf("none: %v", err)
	}
	// A line for a file whose name merely starts with ours doesn't count.
	if _, err := checksum(ghAsset{Name: name}, hexSum+"  "+name+".bak\n"); !errors.Is(err, ErrNoChecksum) {
		t.Errorf("prefix match: %v", err)
	}
	// Malformed digest.
	if _, err := checksum(ghAsset{Name: name, Digest: "sha256:xyz"}, ""); err == nil {
		t.Error("malformed digest accepted")
	}
}

// installSetup returns a fake release and an "installed" program file.
func installSetup(t *testing.T, goos string) (*fakeGitHub, Release, string) {
	t.Helper()
	f := newFake(t)
	f.publish("v1.2.4", []byte("linux v1.2.4"), []byte("windows v1.2.4"))
	rel, ok, err := f.client(goos).Check(context.Background(), "v1.2.3")
	if err != nil || !ok {
		t.Fatalf("Check = %v, %v", ok, err)
	}
	name := "slidemix"
	if goos == "windows" {
		name = "slidemix-v1.2.3-windows.exe"
	}
	exe := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(exe, []byte("old version"), 0o755); err != nil {
		t.Fatal(err)
	}
	return f, rel, exe
}

func okVerify(context.Context, string, string) error { return nil }

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestInstallReplacesInPlace(t *testing.T) {
	for _, goos := range []string{"linux", "windows"} {
		t.Run(goos, func(t *testing.T) {
			f, rel, exe := installSetup(t, goos)
			var verified string
			var lastDone, lastTotal int64
			in := &Installer{
				HTTP: f.srv.Client(), Exe: exe, GOOS: goos,
				Verify: func(_ context.Context, path, v string) error {
					verified = v
					if b, _ := os.ReadFile(path); string(b) != string(f.files[rel.Asset.Name]) {
						t.Errorf("verified file has %q", b)
					}
					return nil
				},
				Progress: func(d, tot int64) { lastDone, lastTotal = d, tot },
			}
			if err := in.Install(context.Background(), rel); err != nil {
				t.Fatal(err)
			}
			if verified != "v1.2.4" {
				t.Errorf("verified %q", verified)
			}
			if lastDone != rel.Asset.Size || lastTotal != rel.Asset.Size {
				t.Errorf("progress %d/%d, want %d", lastDone, lastTotal, rel.Asset.Size)
			}
			got, _ := os.ReadFile(exe)
			if string(got) != string(f.files[rel.Asset.Name]) {
				t.Errorf("program now contains %q", got)
			}
			if runtime.GOOS != "windows" {
				if fi, _ := os.Stat(exe); fi.Mode().Perm()&0o111 == 0 {
					t.Errorf("new program is not executable: %v", fi.Mode())
				}
			}

			// One program and, on Windows, the previous version waiting to
			// be cleaned up. No second version anywhere else.
			want := []string{filepath.Base(exe)}
			if goos == "windows" {
				want = append(want, filepath.Base(exe)+".old")
			}
			if got := dirNames(t, filepath.Dir(exe)); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Errorf("folder has %v, want %v", got, want)
			}

			// The next start removes the leftover.
			if err := Cleanup(exe); err != nil {
				t.Fatal(err)
			}
			if got := dirNames(t, filepath.Dir(exe)); len(got) != 1 || got[0] != filepath.Base(exe) {
				t.Errorf("after cleanup the folder has %v", got)
			}

			// Updating twice in a row (Windows: a stale .old from before)
			// still works.
			os.WriteFile(exe+".old", []byte("stale"), 0o644)
			if err := in.Install(context.Background(), rel); err != nil {
				t.Errorf("second install: %v", err)
			}
		})
	}
}

func TestInstallFailuresKeepOldVersion(t *testing.T) {
	ctx := context.Background()
	check := func(t *testing.T, exe string) {
		t.Helper()
		if got, _ := os.ReadFile(exe); string(got) != "old version" {
			t.Errorf("program changed to %q", got)
		}
		if got := dirNames(t, filepath.Dir(exe)); len(got) != 1 {
			t.Errorf("files left behind: %v", got)
		}
	}

	t.Run("checksum mismatch", func(t *testing.T) {
		f, rel, exe := installSetup(t, "linux")
		f.files[rel.Asset.Name] = []byte("LINUX v1.2.4") // same length as the original
		in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: "linux", Verify: okVerify}
		if err := in.Install(ctx, rel); err == nil || !strings.Contains(err.Error(), "checksum") {
			t.Errorf("err = %v", err)
		}
		check(t, exe)
	})

	t.Run("size mismatch", func(t *testing.T) {
		f, rel, exe := installSetup(t, "linux")
		f.files[rel.Asset.Name] = []byte("short")
		in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: "linux", Verify: okVerify}
		if err := in.Install(ctx, rel); err == nil {
			t.Error("short download accepted")
		}
		check(t, exe)
	})

	t.Run("download fails", func(t *testing.T) {
		f, rel, exe := installSetup(t, "linux")
		delete(f.files, rel.Asset.Name)
		in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: "linux", Verify: okVerify}
		if err := in.Install(ctx, rel); err == nil {
			t.Error("404 accepted")
		}
		check(t, exe)
	})

	t.Run("new version does not run", func(t *testing.T) {
		for _, goos := range []string{"linux", "windows"} {
			f, rel, exe := installSetup(t, goos)
			in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: goos,
				Verify: func(context.Context, string, string) error { return errors.New("GLIBC_2.99 not found") }}
			if err := in.Install(ctx, rel); err == nil || !strings.Contains(err.Error(), "GLIBC") {
				t.Errorf("%s: err = %v", goos, err)
			}
			check(t, exe)
		}
	})

	t.Run("no checksum", func(t *testing.T) {
		f, rel, exe := installSetup(t, "linux")
		rel.Asset.SHA256 = nil
		in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: "linux", Verify: okVerify}
		if err := in.Install(ctx, rel); !errors.Is(err, ErrNoChecksum) {
			t.Errorf("err = %v", err)
		}
		check(t, exe)
	})

	t.Run("cancelled", func(t *testing.T) {
		f, rel, exe := installSetup(t, "linux")
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: "linux", Verify: okVerify}
		if err := in.Install(cctx, rel); err == nil {
			t.Error("cancelled install succeeded")
		}
		check(t, exe)
	})
}

func TestInstallReadOnlyFolder(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("directory permissions work differently on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root can write anywhere")
	}
	f, rel, exe := installSetup(t, "linux")
	dir := filepath.Dir(exe)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	in := &Installer{HTTP: f.srv.Client(), Exe: exe, GOOS: "linux", Verify: okVerify}
	if err := in.Install(context.Background(), rel); !errors.Is(err, ErrNotWritable) {
		t.Errorf("err = %v, want ErrNotWritable", err)
	}
}

func TestSwapWindowsRollsBack(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "slidemix.exe")
	os.WriteFile(exe, []byte("old version"), 0o755)
	// The new file is missing, so the second rename fails.
	if err := swap(filepath.Join(dir, "missing"), exe, "windows"); err == nil {
		t.Fatal("swap succeeded")
	}
	if got, _ := os.ReadFile(exe); string(got) != "old version" {
		t.Errorf("program is %q after a failed swap", got)
	}
	if _, err := os.Stat(exe + ".old"); !os.IsNotExist(err) {
		t.Error(".old left behind after rollback")
	}
}

func TestCleanup(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "slidemix.exe")
	keep := []string{"slidemix.exe", "notes.txt", "slidemix-v1.2.3-windows.exe"}
	for _, n := range append(keep, "slidemix.exe.old", tempPrefix+"123.exe", tempPrefix+"456") {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644)
	}
	if err := CleanupSoon(context.Background(), exe, 3, 0); err != nil {
		t.Fatal(err)
	}
	got := dirNames(t, dir)
	if strings.Join(got, ",") != "notes.txt,slidemix-v1.2.3-windows.exe,slidemix.exe" {
		t.Errorf("left %v", got)
	}
	// Nothing to do is fine too.
	if err := Cleanup(exe); err != nil {
		t.Error(err)
	}
}

func TestAssetNamesMatchBuildScript(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "..", "scripts", "build.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`linux="slidemix-${version}-linux"`, `windows="slidemix-${version}-windows.exe"`} {
		if !strings.Contains(string(script), want) {
			t.Errorf("scripts/build.sh no longer has %s; keep AssetName in step", want)
		}
	}
	l, _ := AssetName("linux", "v1.2.3")
	w, _ := AssetName("windows", "v1.2.3")
	if l != "slidemix-v1.2.3-linux" || w != "slidemix-v1.2.3-windows.exe" {
		t.Errorf("AssetName: %s, %s", l, w)
	}
}
