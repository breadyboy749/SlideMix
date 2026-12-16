// Package update finds newer SlideMix releases on GitHub and replaces the
// running program with one, in place.
//
// Nothing is installed without the user's go-ahead: the GUI calls Latest to
// learn about a release and Install only when the user clicks Update.
// Downloads are checked against the SHA-256 checksum GitHub publishes for
// each release file (falling back to the checksum list in the release notes)
// and must run and report the expected version before they replace anything.
package update

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The repository releases are published to.
const (
	Owner = "breadyboy749"
	Repo  = "SlideMix"
)

// DefaultAPI is GitHub's REST API.
const DefaultAPI = "https://api.github.com"

const maxMetadataSize = 4 << 20 // a release's JSON is a few KiB

var (
	// ErrNotRelease means the running build is not a release (e.g. "dev"
	// or a CI build), which never updates itself.
	ErrNotRelease = errors.New("this build is not a release")
	// ErrUnsupported means there is no release file for this OS.
	ErrUnsupported = errors.New("no release file for this operating system")
	// ErrNoChecksum means the release has no SHA-256 for its file; it is
	// not installed then.
	ErrNoChecksum = errors.New("the release has no SHA-256 checksum for its file")
)

// Release is a newer release that can be installed.
type Release struct {
	Version string // tag, e.g. v1.2.4
	PageURL string // the release's web page (notes, manual download)
	Asset   Asset
}

// Asset is the release file for this OS.
type Asset struct {
	Name   string
	URL    string
	Size   int64
	SHA256 []byte
}

// Client asks GitHub for the latest release.
type Client struct {
	HTTP      *http.Client // nil: a client with a 30 s timeout
	API       string       // "" means DefaultAPI
	Owner     string       // "" means Owner
	Repo      string       // "" means Repo
	GOOS      string       // which release file to pick
	UserAgent string       // GitHub requires one
}

// Check returns the latest release if it is newer than current. ok is
// false when current is already up to date.
func (c *Client) Check(ctx context.Context, current string) (rel Release, ok bool, err error) {
	cur, valid := ParseVersion(current)
	if !valid {
		return Release{}, false, ErrNotRelease
	}
	rel, err = c.Latest(ctx)
	if err != nil {
		return Release{}, false, err
	}
	latest, _ := ParseVersion(rel.Version) // validated by Latest
	if !latest.Newer(cur) {
		return Release{}, false, nil
	}
	return rel, true, nil
}

type ghRelease struct {
	TagName    string    `json:"tag_name"`
	HTMLURL    string    `json:"html_url"`
	Body       string    `json:"body"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
	Digest             string `json:"digest"` // "sha256:<hex>"; null on old releases
}

// Latest returns the newest published (non-draft, non-prerelease) release
// and its file for c.GOOS.
func (c *Client) Latest(ctx context.Context) (Release, error) {
	api := strings.TrimRight(or(c.API, DefaultAPI), "/")
	u := fmt.Sprintf("%s/repos/%s/%s/releases/latest", api,
		url.PathEscape(or(c.Owner, Owner)), url.PathEscape(or(c.Repo, Repo)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", or(c.UserAgent, "SlideMix"))

	resp, err := httpClient(c.HTTP).Do(req)
	if err != nil {
		return Release{}, fmt.Errorf("ask GitHub for the latest release: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataSize+1))
	if err != nil {
		return Release{}, fmt.Errorf("read release information: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		// Also what a private repository looks like without a token.
		return Release{}, errors.New("no published release found (is the repository public?)")
	case resp.StatusCode != http.StatusOK:
		return Release{}, fmt.Errorf("GitHub answered %s", resp.Status)
	case len(data) > maxMetadataSize:
		return Release{}, errors.New("release information is too large")
	}
	var gh ghRelease
	if err := json.Unmarshal(data, &gh); err != nil {
		return Release{}, fmt.Errorf("parse release information: %w", err)
	}
	return c.pick(gh)
}

func (c *Client) pick(gh ghRelease) (Release, error) {
	if gh.Draft || gh.Prerelease {
		return Release{}, errors.New("latest release is a draft or prerelease")
	}
	if _, ok := ParseVersion(gh.TagName); !ok {
		return Release{}, fmt.Errorf("latest release has an unexpected tag %q", gh.TagName)
	}
	name, err := AssetName(c.GOOS, gh.TagName)
	if err != nil {
		return Release{}, err
	}
	rel := Release{Version: gh.TagName, PageURL: gh.HTMLURL}
	for _, a := range gh.Assets {
		if a.Name != name {
			continue
		}
		if u, err := url.Parse(a.BrowserDownloadURL); err != nil || u.Scheme != "https" {
			return Release{}, fmt.Errorf("release file %s has no https download link", name)
		}
		sum, err := checksum(a, gh.Body)
		if err != nil {
			return Release{}, err
		}
		rel.Asset = Asset{Name: a.Name, URL: a.BrowserDownloadURL, Size: a.Size, SHA256: sum}
		return rel, nil
	}
	return Release{}, fmt.Errorf("release %s has no file named %s", gh.TagName, name)
}

// checksum prefers the digest GitHub computes for every uploaded file and
// falls back to the "<sha256>  <name>" list in the release notes. If both
// exist they must agree.
func checksum(a ghAsset, notes string) ([]byte, error) {
	var fromAPI, fromNotes []byte
	if hexSum, ok := strings.CutPrefix(a.Digest, "sha256:"); ok {
		b, err := hex.DecodeString(hexSum)
		if err != nil || len(b) != 32 {
			return nil, fmt.Errorf("GitHub sent a malformed checksum for %s", a.Name)
		}
		fromAPI = b
	}
	re := regexp.MustCompile(`(?m)^([0-9a-fA-F]{64})[ \t]+\*?` + regexp.QuoteMeta(a.Name) + `[ \t]*\r?$`)
	if m := re.FindStringSubmatch(notes); m != nil {
		fromNotes, _ = hex.DecodeString(m[1])
	}
	switch {
	case fromAPI != nil && fromNotes != nil && !bytes.Equal(fromAPI, fromNotes):
		return nil, fmt.Errorf("the checksums for %s in the release notes and from GitHub differ", a.Name)
	case fromAPI != nil:
		return fromAPI, nil
	case fromNotes != nil:
		return fromNotes, nil
	}
	return nil, ErrNoChecksum
}

// AssetName is the release file for goos, as scripts/build.sh names it.
func AssetName(goos, tag string) (string, error) {
	switch goos {
	case "linux":
		return "slidemix-" + tag + "-linux", nil
	case "windows":
		return "slidemix-" + tag + "-windows.exe", nil
	}
	return "", ErrUnsupported
}

// Version is a release version vMAJOR.MINOR.PATCH.
type Version [3]int

var versionRE = regexp.MustCompile(`^v(\d{1,9})\.(\d{1,9})\.(\d{1,9})$`)

// ParseVersion accepts exactly vX.Y.Z, the only tags releases use.
func ParseVersion(s string) (Version, bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return Version{}, false
	}
	var v Version
	for i := range v {
		v[i], _ = strconv.Atoi(m[i+1])
	}
	return v, true
}

// Newer reports whether v is a later version than o.
func (v Version) Newer(o Version) bool {
	for i := range v {
		if v[i] != o[i] {
			return v[i] > o[i]
		}
	}
	return false
}

func httpClient(c *http.Client) *http.Client {
	if c != nil {
		return c
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
