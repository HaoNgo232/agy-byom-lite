package version

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	checksumsAssetName      = "SHA256SUMS.txt"
	updateCheckTimeout      = 10 * time.Second
	maxReleaseMetadataBytes = 1 << 20 // 1 MiB
)

var (
	releasesAPIURL = "https://api.github.com/repos/" + RepoOwner + "/" + RepoName + "/releases/latest"
	httpClient     *http.Client
)

// UpdateInfo describes the result of checking GitHub Releases for a newer version.
type UpdateInfo struct {
	Current      string `json:"current"`
	Latest       string `json:"latest,omitempty"`
	HasUpdate    bool   `json:"hasUpdate"`
	DownloadURL  string `json:"downloadUrl,omitempty"`
	ChecksumsURL string `json:"checksumsUrl,omitempty"`
	ReleaseURL   string `json:"releaseUrl,omitempty"`
	Notes        string `json:"notes,omitempty"`
}

// IsNewer reports whether latest is a strictly newer semantic version than current.
// Leading "v"/"V" prefixes are ignored, missing minor/patch components default to 0,
// build metadata after "+" is ignored, and pre-release suffixes follow SemVer precedence.
func IsNewer(latest, current string) bool {
	return compareSemver(latest, current) > 0
}

type semverParts struct {
	nums [3]int
	pre  string
}

func compareSemver(a, b string) int {
	pa := parseSemver(a)
	pb := parseSemver(b)
	for i := 0; i < 3; i++ {
		if pa.nums[i] != pb.nums[i] {
			if pa.nums[i] < pb.nums[i] {
				return -1
			}
			return 1
		}
	}
	return comparePrerelease(pa.pre, pb.pre)
}

func parseSemver(v string) semverParts {
	var out semverParts
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if i := strings.IndexByte(v, '-'); i >= 0 {
		out.pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil {
			continue
		}
		out.nums[i] = n
	}
	return out
}

func comparePrerelease(a, b string) int {
	if a == b {
		return 0
	}
	if a == "" {
		return 1
	}
	if b == "" {
		return -1
	}
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		if as[i] == bs[i] {
			continue
		}
		an, aerr := strconv.Atoi(as[i])
		bn, berr := strconv.Atoi(bs[i])
		switch {
		case aerr == nil && berr == nil:
			if an < bn {
				return -1
			}
			return 1
		case aerr == nil:
			return -1
		case berr == nil:
			return 1
		default:
			if as[i] < bs[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(as) < len(bs):
		return -1
	case len(as) > len(bs):
		return 1
	default:
		return 0
	}
}

func stripVersionPrefix(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	return v
}

func userAgent() string {
	return RepoName + "/" + Version
}

// CheckLatest queries the GitHub latest release API for RepoOwner/RepoName.
func CheckLatest(ctx context.Context) (UpdateInfo, error) {
	info := UpdateInfo{Current: Version}
	if ctx == nil {
		ctx = context.Background()
	}
	reqCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	client := getHTTPClient(updateCheckTimeout)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, releasesAPIURL, nil)
	if err != nil {
		return info, fmt.Errorf("build release check request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent())
	req.Header.Set("Accept", "application/vnd.github+json")

	res, err := client.Do(req)
	if err != nil {
		return info, fmt.Errorf("check latest release: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return info, fmt.Errorf("check latest release: unexpected status %d", res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxReleaseMetadataBytes+1))
	if err != nil {
		return info, fmt.Errorf("read latest release: %w", err)
	}
	if len(body) > maxReleaseMetadataBytes {
		return info, fmt.Errorf("release metadata exceeds %d byte limit", maxReleaseMetadataBytes)
	}

	var release struct {
		TagName    string `json:"tag_name"`
		HTMLURL    string `json:"html_url"`
		Body       string `json:"body"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return info, fmt.Errorf("decode latest release: %w", err)
	}

	latest := stripVersionPrefix(release.TagName)
	if latest == "" {
		return info, fmt.Errorf("release payload has no tag_name")
	}

	info.Latest = latest
	info.ReleaseURL = strings.TrimSpace(release.HTMLURL)
	info.Notes = release.Body

	for _, a := range release.Assets {
		url := strings.TrimSpace(a.BrowserDownloadURL)
		if url == "" {
			continue
		}
		switch a.Name {
		case AssetName:
			info.DownloadURL = url
		case checksumsAssetName:
			info.ChecksumsURL = url
		}
	}

	if release.Draft || release.Prerelease || !IsNewer(info.Latest, info.Current) {
		info.HasUpdate = false
		return info, nil
	}

	if info.DownloadURL == "" {
		return info, fmt.Errorf("release %s is missing asset %s", release.TagName, AssetName)
	}
	if info.ChecksumsURL == "" {
		return info, fmt.Errorf("release %s is missing %s", release.TagName, checksumsAssetName)
	}

	info.HasUpdate = true
	return info, nil
}
