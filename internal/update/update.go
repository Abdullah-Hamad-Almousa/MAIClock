// Package update checks GitHub Releases for newer MAIClock versions.
//
// Network calls are intended strictly for the on-demand GUI process so the
// background daemon remains offline and within its memory budget.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// WebsiteURL is the official MAIClock website.
	WebsiteURL = "https://modelai.website"
	// RepoURL is the official MAIClock GitHub repository URL.
	RepoURL = "https://github.com/Abdullah-Hamad-Almousa/MAIClock"
	// ReleasesURL is the GitHub Releases page URL.
	ReleasesURL = "https://github.com/Abdullah-Hamad-Almousa/MAIClock/releases"
	// LatestReleaseAPIURL is the GitHub API endpoint for the latest published release.
	LatestReleaseAPIURL = "https://api.github.com/repos/Abdullah-Hamad-Almousa/MAIClock/releases/latest"
	// DefaultTimeout bounds HTTP requests made during update checks.
	DefaultTimeout = 5 * time.Second

	maxResponseBytes = 1 << 20
)

// ErrNoReleases is returned when GitHub reports 404 (no published releases yet).
var ErrNoReleases = errors.New("no published releases found")

// Result reports the outcome of a release check against GitHub Releases.
type Result struct {
	CurrentVersion  string
	LatestVersion   string
	ReleaseURL      string
	UpdateAvailable bool
	CheckedAt       time.Time
}

// NormalizeVersion extracts the base version token (for example, stripping
// commit/build metadata appended by FullVersion) and removes a leading 'v'/'V'.
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if fields := strings.Fields(v); len(fields) > 0 {
		v = fields[0]
	}
	if len(v) > 1 && (v[0] == 'v' || v[0] == 'V') {
		v = v[1:]
	}
	return v
}

type semver struct {
	major  int
	minor  int
	patch  int
	pre    []string
	hasPre bool
}

func parseSemver(raw string) (semver, bool) {
	v := NormalizeVersion(raw)
	if v == "" || strings.EqualFold(v, "dev") {
		return semver{}, false
	}
	if idx := strings.IndexByte(v, '+'); idx >= 0 {
		v = v[:idx]
	}
	core := v
	var prePart string
	hasPre := false
	if idx := strings.IndexByte(v, '-'); idx >= 0 {
		core = v[:idx]
		prePart = v[idx+1:]
		if prePart == "" {
			return semver{}, false
		}
		hasPre = true
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	patch, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil || major < 0 || minor < 0 || patch < 0 {
		return semver{}, false
	}
	var pre []string
	if hasPre {
		pre = strings.Split(prePart, ".")
		for _, id := range pre {
			if id == "" {
				return semver{}, false
			}
		}
	}
	return semver{
		major:  major,
		minor:  minor,
		patch:  patch,
		pre:    pre,
		hasPre: hasPre,
	}, true
}

// CompareVersions compares two SemVer 2.0 version strings (ignoring leading 'v'
// and any trailing build metadata). It returns -1 if current < latest, 0 if
// equal, +1 if current > latest, and valid=false if either string is not valid
// SemVer (for example "dev").
func CompareVersions(current, latest string) (cmp int, valid bool) {
	a, okA := parseSemver(current)
	b, okB := parseSemver(latest)
	if !okA || !okB {
		return 0, false
	}
	switch {
	case a.major != b.major:
		return cmpInt(a.major, b.major), true
	case a.minor != b.minor:
		return cmpInt(a.minor, b.minor), true
	case a.patch != b.patch:
		return cmpInt(a.patch, b.patch), true
	}
	if !a.hasPre && !b.hasPre {
		return 0, true
	}
	if a.hasPre && !b.hasPre {
		return -1, true
	}
	if !a.hasPre && b.hasPre {
		return 1, true
	}
	minLen := len(a.pre)
	if len(b.pre) < minLen {
		minLen = len(b.pre)
	}
	for i := 0; i < minLen; i++ {
		if a.pre[i] == b.pre[i] {
			continue
		}
		ai, aNum := strconv.Atoi(a.pre[i])
		bi, bNum := strconv.Atoi(b.pre[i])
		switch {
		case aNum == nil && bNum == nil:
			return cmpInt(ai, bi), true
		case aNum == nil:
			return -1, true
		case bNum == nil:
			return 1, true
		default:
			if a.pre[i] < b.pre[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return cmpInt(len(a.pre), len(b.pre)), true
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

type githubRelease struct {
	TagName    string `json:"tag_name"`
	HTMLURL    string `json:"html_url"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
}

// Check queries the official GitHub Releases API for the latest MAIClock release.
func Check(ctx context.Context, currentVersion string) (Result, error) {
	return CheckWithClient(ctx, currentVersion, nil, LatestReleaseAPIURL)
}

// CheckWithClient queries apiURL using client (or defaults when nil/empty).
func CheckWithClient(ctx context.Context, currentVersion string, client *http.Client, apiURL string) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = &http.Client{Timeout: DefaultTimeout}
	}
	if strings.TrimSpace(apiURL) == "" {
		apiURL = LatestReleaseAPIURL
	}

	cur := NormalizeVersion(currentVersion)
	uaVer := cur
	if uaVer == "" {
		uaVer = "dev"
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return Result{}, fmt.Errorf("create update request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "MAIClock/"+uaVer)

	resp, err := client.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("request latest release: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return Result{
			CurrentVersion: cur,
			ReleaseURL:     ReleasesURL,
			CheckedAt:      time.Now(),
		}, ErrNoReleases
	}
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("github api status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return Result{}, fmt.Errorf("read update response: %w", err)
	}

	var rel githubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return Result{}, fmt.Errorf("parse update response: %w", err)
	}

	latest := NormalizeVersion(rel.TagName)
	if latest == "" {
		return Result{}, errors.New("update response missing tag_name")
	}

	releaseURL := strings.TrimSpace(rel.HTMLURL)
	if !strings.HasPrefix(releaseURL, "https://") {
		releaseURL = ReleasesURL
	}

	cmp, valid := CompareVersions(currentVersion, latest)
	available := valid && cmp < 0 && !rel.Draft

	return Result{
		CurrentVersion:  cur,
		LatestVersion:   latest,
		ReleaseURL:      releaseURL,
		UpdateAvailable: available,
		CheckedAt:       time.Now(),
	}, nil
}
