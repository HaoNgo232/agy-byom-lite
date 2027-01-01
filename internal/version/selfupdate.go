package version

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	maxChecksumsBytes     = 1 << 20   // 1 MiB
	maxReleaseAssetBytes  = 128 << 20 // 128 MiB
	selfUpdateHTTPTimeout = 2 * time.Minute
	maxHTTPRedirects      = 10
)

// ParseChecksumForAsset parses a SHA256SUMS.txt payload and returns the
// lowercase 64-character hex SHA-256 digest for assetName. It supports both
// "<hex>  <name>" and "<hex> *<name>" formats (with optional leading "./").
func ParseChecksumForAsset(checksums []byte, assetName string) (string, error) {
	assetName = strings.TrimSpace(assetName)
	if assetName == "" {
		return "", errors.New("asset name is required")
	}

	var matched string
	for _, rawLine := range strings.Split(string(checksums), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		name := strings.TrimPrefix(strings.TrimPrefix(fields[1], "*"), "./")
		if name != assetName {
			continue
		}
		if len(sum) != 64 {
			return "", fmt.Errorf("invalid SHA-256 digest length for %s", assetName)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return "", fmt.Errorf("invalid SHA-256 digest for %s: %w", assetName, err)
		}
		if matched != "" && matched != sum {
			return "", fmt.Errorf("conflicting checksum entries for %s", assetName)
		}
		matched = sum
	}
	if matched == "" {
		return "", fmt.Errorf("no checksum entry for %s", assetName)
	}
	return matched, nil
}

// ApplySelfUpdate downloads info.ChecksumsURL and info.DownloadURL to a temp
// file next to targetExe (same volume for atomic rename), verifies its SHA-256
// digest strictly, renames targetExe to targetExe+".old", and renames the temp
// file into place. On failure it cleans up the temp file and restores targetExe
// if it was already moved.
func ApplySelfUpdate(ctx context.Context, info UpdateInfo, targetExe string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	targetExe = strings.TrimSpace(targetExe)
	if targetExe == "" {
		return errors.New("target executable path is required")
	}
	targetExe, err := filepath.Abs(targetExe)
	if err != nil {
		return fmt.Errorf("resolve target executable path: %w", err)
	}
	if strings.TrimSpace(info.ChecksumsURL) == "" {
		return errors.New("checksums URL is required")
	}
	if strings.TrimSpace(info.DownloadURL) == "" {
		return errors.New("download URL is required")
	}
	if err := validateDownloadURL(info.ChecksumsURL); err != nil {
		return fmt.Errorf("invalid checksums URL: %w", err)
	}
	if err := validateDownloadURL(info.DownloadURL); err != nil {
		return fmt.Errorf("invalid download URL: %w", err)
	}

	client := getHTTPClient(selfUpdateHTTPTimeout)

	expectedHex, err := fetchChecksums(ctx, client, info.ChecksumsURL, AssetName)
	if err != nil {
		return err
	}

	dir := filepath.Dir(targetExe)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("prepare update directory: %w", err)
	}

	tmpPath, err := downloadVerified(ctx, client, info.DownloadURL, dir, expectedHex)
	if err != nil {
		return err
	}

	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if runtime.GOOS != "windows" {
		if err := os.Chmod(tmpPath, 0o755); err != nil {
			return fmt.Errorf("chmod updated binary: %w", err)
		}
	}

	if err := swapBinary(tmpPath, targetExe); err != nil {
		return err
	}
	committed = true
	return nil
}

// CleanupOldBinary best-effort removes the previous executable backup created
// by ApplySelfUpdate (exePath + ".old").
func CleanupOldBinary(exePath string) {
	exePath = strings.TrimSpace(exePath)
	if exePath == "" {
		return
	}
	_ = os.Remove(exePath + ".old")
}

func fetchChecksums(ctx context.Context, client *http.Client, checksumsURL, assetName string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, updateCheckTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, checksumsURL, nil)
	if err != nil {
		return "", fmt.Errorf("build checksums request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent())

	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download checksums: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download checksums: unexpected status %d", res.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(res.Body, maxChecksumsBytes+1))
	if err != nil {
		return "", fmt.Errorf("read checksums: %w", err)
	}
	if len(body) > maxChecksumsBytes {
		return "", fmt.Errorf("checksums file exceeds %d byte limit", maxChecksumsBytes)
	}

	return ParseChecksumForAsset(body, assetName)
}

func downloadVerified(ctx context.Context, client *http.Client, downloadURL, dir, expectedHex string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return "", fmt.Errorf("build asset download request: %w", err)
	}
	req.Header.Set("User-Agent", userAgent())

	res, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download update: %w", err)
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download update: unexpected status %d", res.StatusCode)
	}
	if res.ContentLength > maxReleaseAssetBytes {
		return "", fmt.Errorf("update asset Content-Length (%d bytes) exceeds %d byte limit", res.ContentLength, maxReleaseAssetBytes)
	}

	tmpFile, err := os.CreateTemp(dir, ".agy-byom-lite-update-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create temp update file: %w", err)
	}
	tmpPath := tmpFile.Name()
	keep := false
	defer func() {
		if tmpFile != nil {
			_ = tmpFile.Close()
		}
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(res.Body, maxReleaseAssetBytes+1)
	n, err := io.Copy(tmpFile, io.TeeReader(limited, hasher))
	if err != nil {
		return "", fmt.Errorf("download update: %w", err)
	}
	if n == 0 {
		return "", errors.New("downloaded update file is empty")
	}
	if n > maxReleaseAssetBytes {
		return "", fmt.Errorf("update asset exceeds %d byte limit", maxReleaseAssetBytes)
	}

	actualHex := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualHex, expectedHex) {
		return "", fmt.Errorf("checksum mismatch for %s: got %s, want %s", AssetName, actualHex, expectedHex)
	}

	if err := tmpFile.Sync(); err != nil {
		return "", fmt.Errorf("sync temp update file: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("close temp update file: %w", err)
	}
	tmpFile = nil
	keep = true
	return tmpPath, nil
}

func getHTTPClient(defaultTimeout time.Duration) *http.Client {
	var c http.Client
	if httpClient != nil {
		c = *httpClient
	} else {
		c.Timeout = defaultTimeout
	}
	prevCheck := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxHTTPRedirects {
			return fmt.Errorf("stopped after %d redirects", maxHTTPRedirects)
		}
		if err := validateDownloadURL(req.URL.String()); err != nil {
			return err
		}
		if len(via) > 0 && !sameOriginURL(via[len(via)-1].URL, req.URL) {
			req.Header.Del("Authorization")
			req.Header.Del("Proxy-Authorization")
			req.Header.Del("Cookie")
		}
		if prevCheck != nil {
			return prevCheck(req, via)
		}
		return nil
	}
	return &c
}

func validateDownloadURL(rawURL string) error {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return err
	}
	if u.Host == "" {
		return errors.New("missing host")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		if isLoopbackHost(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("insecure http URL %q rejected", rawURL)
	default:
		return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}
}

func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func sameOriginURL(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}
