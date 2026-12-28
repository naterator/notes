package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	semver "github.com/blang/semver/v4"
)

const (
	maxMetadata            = 8 << 20
	maxDownload            = 64 << 20
	defaultMetadataTimeout = 30 * time.Second
	defaultDownloadTimeout = 15 * time.Minute
)

var releaseTag = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+$`)

var supportedReleaseTargets = map[string]struct{}{
	"darwin/amd64": {}, "darwin/arm64": {},
	"dragonfly/amd64": {},
	"freebsd/amd64":   {}, "freebsd/arm64": {},
	"illumos/amd64": {},
	"linux/amd64":   {}, "linux/arm": {}, "linux/arm64": {},
	"netbsd/amd64": {}, "netbsd/arm64": {},
	"openbsd/amd64": {}, "openbsd/arm64": {},
	"plan9/amd64":   {},
	"solaris/amd64": {},
	"windows/amd64": {}, "windows/arm64": {},
}

// AssetVerifier authenticates the exact release tag and downloaded asset. A
// production verifier should bind the repository, tag, asset name, and SHA-256
// digest to GitHub's signed immutable-release statement.
type AssetVerifier func(context.Context, Release, Asset, string) error

type Client struct {
	HTTP       *http.Client
	APIBase    string
	Executable string
	OS, Arch   string

	// VerifyAsset is called after download and checksum validation, before
	// decompression or replacement. It is injectable so the Sigstore/GitHub
	// verifier can remain independent of this package.
	VerifyAsset AssetVerifier
}

type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"`
}

type Release struct {
	Tag        string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Immutable  *bool   `json:"immutable"`
	Assets     []Asset `json:"assets"`
	HTMLURL    string  `json:"html_url"`
}

type CheckResult struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	URL       string `json:"url"`
}

type httpStatusError struct {
	URL         string
	StatusCode  int
	Status      string
	RateLimited bool
	RetryHint   string
}

func (e *httpStatusError) Error() string {
	message := fmt.Sprintf("HTTP %s", e.Status)
	if e.RateLimited {
		message += "; rate limit exceeded"
	}
	if e.RetryHint != "" {
		message += "; " + e.RetryHint
	}
	return message
}

type stageError struct {
	Stage    string
	Endpoint string
	Phase    string
	Elapsed  time.Duration
	Err      error
}

func (e *stageError) Error() string {
	result := "failed"
	switch {
	case errors.Is(e.Err, context.DeadlineExceeded):
		result = "timed out"
	case errors.Is(e.Err, context.Canceled):
		result = "canceled"
	}
	message := fmt.Sprintf("%s: GET %s", e.Stage, e.Endpoint)
	if e.Phase != "" {
		message += " during " + e.Phase
	}
	message += fmt.Sprintf(" %s after %s", result, formatDuration(e.Elapsed, 0))
	if detail := errorDetail(e.Err); detail != "" {
		message += ": " + detail
	}
	return message
}

func (e *stageError) Unwrap() error { return e.Err }

func diagnosticEndpoint(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		if cut := strings.IndexAny(endpoint, "?#"); cut >= 0 {
			return endpoint[:cut]
		}
		return endpoint
	}
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	parsed.RawFragment = ""
	parsed.User = nil
	return parsed.String()
}

func errorDetail(err error) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err.Error()
	}
	return err.Error()
}

func formatDuration(duration, round time.Duration) string {
	if duration <= 0 {
		return "0s"
	}
	if round <= 0 {
		round = time.Millisecond
		if duration < round {
			round = time.Microsecond
		}
	}
	rounded := duration.Round(round)
	if rounded <= 0 {
		rounded = round
	}
	return rounded.String()
}

func stageFailure(stage, endpoint, phase string, started time.Time, err error) error {
	if err == nil {
		return nil
	}
	return &stageError{Stage: stage, Endpoint: diagnosticEndpoint(endpoint), Phase: phase, Elapsed: time.Since(started), Err: err}
}

func retryGuidance(statusCode int, header http.Header, now time.Time) (bool, string) {
	retryAfterRaw := strings.TrimSpace(header.Get("Retry-After"))
	retryAfter, retryAfterOK := parseRetryAfter(retryAfterRaw, now)
	resetRaw := strings.TrimSpace(header.Get("X-RateLimit-Reset"))
	resetAt, resetOK := parseRateLimitReset(resetRaw)
	remaining := strings.TrimSpace(header.Get("X-RateLimit-Remaining"))
	rateLimited := statusCode == http.StatusTooManyRequests ||
		statusCode == http.StatusForbidden && (remaining == "0" || retryAfterOK)
	retryHint := ""
	if retryAfterOK {
		retryHint = fmt.Sprintf("retry after %s (Retry-After: %s)", formatDuration(retryAfter, time.Second), retryAfterRaw)
	}
	if rateLimited {
		if retryHint != "" {
			return true, retryHint
		}
		if resetOK && resetAt.After(now) {
			return true, fmt.Sprintf("retry after %s (X-RateLimit-Reset %s)", formatDuration(resetAt.Sub(now), time.Second), resetRaw)
		}
		if resetOK {
			return true, "rate limit reset has passed; retry now"
		}
		return true, "retry later"
	}
	return false, retryHint
}

func parseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	if value == "" {
		return 0, false
	}
	const maxSeconds = int64((1<<63 - 1) / int64(time.Second))
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil {
		if seconds < 0 || seconds > maxSeconds {
			return 0, false
		}
		return time.Duration(seconds) * time.Second, true
	}
	if when, err := http.ParseTime(value); err == nil {
		delay := when.Sub(now)
		if delay < 0 {
			delay = 0
		}
		return delay, true
	}
	return 0, false
}

func parseRateLimitReset(value string) (time.Time, bool) {
	if value == "" {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(value, 10, 64)
	if err != nil || seconds <= 0 {
		return time.Time{}, false
	}
	return time.Unix(seconds, 0), true
}

func newHTTPStatusError(endpoint string, response *http.Response, now time.Time) *httpStatusError {
	rateLimited, hint := retryGuidance(response.StatusCode, response.Header, now)
	return &httpStatusError{
		URL:         diagnosticEndpoint(endpoint),
		StatusCode:  response.StatusCode,
		Status:      response.Status,
		RateLimited: rateLimited,
		RetryHint:   hint,
	}
}

// ValidVersion reports whether version is a supported explicit release spelling.
// GitHub repositories may publish either 1.2.3 or v1.2.3 tags.
func ValidVersion(version string) bool {
	if !releaseTag.MatchString(version) {
		return false
	}
	_, err := semver.Parse(strings.TrimPrefix(version, "v"))
	return err == nil
}

func (c Client) defaults() Client {
	if c.HTTP == nil {
		if transport, ok := http.DefaultTransport.(*http.Transport); ok {
			transport = transport.Clone()
			transport.ResponseHeaderTimeout = defaultMetadataTimeout
			c.HTTP = &http.Client{Transport: transport, Timeout: defaultDownloadTimeout}
		} else {
			// Preserve an injected RoundTripper used by embedders and tests.
			c.HTTP = http.DefaultClient
		}
	}
	if c.APIBase == "" {
		c.APIBase = "https://api.github.com"
	}
	if c.OS == "" {
		c.OS = runtime.GOOS
	}
	if c.Arch == "" {
		c.Arch = runtime.GOARCH
	}
	if c.VerifyAsset == nil {
		c.VerifyAsset = defaultAssetVerifier(c)
	}
	return c
}

func (c Client) request(ctx context.Context, stage, endpoint string, started time.Time) (io.ReadCloser, error) {
	c = c.defaults()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, stageFailure(stage, endpoint, "request", started, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "notes-updater")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := c.HTTP.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return nil, stageFailure(stage, endpoint, "response headers", started, err)
	}
	if res.StatusCode != http.StatusOK {
		statusErr := newHTTPStatusError(endpoint, res, time.Now())
		_ = res.Body.Close()
		return nil, stageFailure(stage, endpoint, "", started, statusErr)
	}
	return res.Body, nil
}

func (c Client) get(ctx context.Context, stage, endpoint string, limit int64) ([]byte, error) {
	started := time.Now()
	metadataContext, cancel := context.WithTimeout(ctx, defaultMetadataTimeout)
	defer cancel()
	body, err := c.request(metadataContext, stage, endpoint, started)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	value, err := io.ReadAll(io.LimitReader(body, limit+1))
	if ctxErr := metadataContext.Err(); ctxErr != nil {
		return nil, stageFailure(stage, endpoint, "response body", started, ctxErr)
	}
	if err != nil {
		return nil, stageFailure(stage, endpoint, "response body", started, err)
	}
	if int64(len(value)) > limit {
		return nil, stageFailure(stage, endpoint, "response body", started, fmt.Errorf("response body exceeds %d bytes", limit))
	}
	return value, nil
}

func (c Client) Release(ctx context.Context, version string) (Release, error) {
	c = c.defaults()
	endpoint := "latest"
	if version != "" {
		if !ValidVersion(version) {
			return Release{}, fmt.Errorf("release version must be MAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH")
		}
		endpoint = "tags/" + version
	}
	base := strings.TrimRight(c.APIBase, "/") + "/repos/" + githubReleaseRepository + "/releases/"
	metadataURL, started := base+endpoint, time.Now()
	body, err := c.get(ctx, "release metadata", metadataURL, maxMetadata)
	// GitHub treats v1.2.3 and 1.2.3 as different tag URLs. Accept either
	// spelling while still checking that the returned semantic version matches.
	if err != nil && version != "" {
		var statusErr *httpStatusError
		if errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusNotFound {
			alternate := strings.TrimPrefix(version, "v")
			if !strings.HasPrefix(version, "v") {
				alternate = "v" + version
			}
			metadataURL, started = base+"tags/"+alternate, time.Now()
			body, err = c.get(ctx, "release metadata", metadataURL, maxMetadata)
		}
	}
	if err != nil {
		return Release{}, err
	}
	var release Release
	if err := json.Unmarshal(body, &release); err != nil {
		return release, stageFailure("release metadata", metadataURL, "response body", started, fmt.Errorf("decode release metadata: %w", err))
	}
	if release.Draft || version == "" && release.Prerelease {
		return release, fmt.Errorf("release is draft or prerelease")
	}
	if !ValidVersion(release.Tag) {
		return release, fmt.Errorf("invalid release tag %q", release.Tag)
	}
	if version != "" {
		requested, _ := semver.Parse(strings.TrimPrefix(version, "v"))
		actual, _ := semver.Parse(strings.TrimPrefix(release.Tag, "v"))
		if !actual.EQ(requested) {
			return release, fmt.Errorf("release endpoint returned %s instead of requested %s", release.Tag, version)
		}
	}
	return release, nil
}

func (c Client) Check(ctx context.Context, current, version string) (CheckResult, Release, error) {
	release, err := c.Release(ctx, version)
	if err != nil {
		return CheckResult{}, release, err
	}
	result := CheckResult{Current: current, Latest: release.Tag, URL: release.HTMLURL}
	latest, _ := semver.Parse(strings.TrimPrefix(release.Tag, "v"))
	have, err := semver.Parse(strings.TrimPrefix(current, "v"))
	if err != nil {
		result.Available = true
	} else if version != "" {
		result.Available = !latest.EQ(have)
	} else {
		result.Available = latest.GT(have)
	}
	return result, release, nil
}

func asset(release Release, name string) (Asset, error) {
	for _, candidate := range release.Assets {
		if candidate.Name == name && candidate.URL != "" {
			return candidate, nil
		}
	}
	return Asset{}, fmt.Errorf("release %s lacks %s (%s)", release.Tag, name, release.HTMLURL)
}

func digest(asset Asset) (string, error) {
	value, ok := strings.CutPrefix(strings.TrimSpace(asset.Digest), "sha256:")
	if !ok || len(value) != 64 {
		return "", fmt.Errorf("release asset %s lacks a valid SHA-256 digest", asset.Name)
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("release asset %s has an invalid SHA-256 digest: %w", asset.Name, err)
	}
	return strings.ToLower(value), nil
}

func (c Client) checksum(ctx context.Context, binary Asset, sidecar Asset) (string, error) {
	if sidecar.URL != "" {
		body, err := c.get(ctx, "checksum asset", sidecar.URL, 64<<10)
		if err != nil {
			return "", fmt.Errorf("download checksum asset %q: %w", sidecar.Name, err)
		}
		value, err := parseSHA256File(string(body), binary.Name)
		if err != nil {
			return "", fmt.Errorf("parse checksum asset %q: %w", sidecar.Name, err)
		}
		return value, nil
	}
	// GitHub's release API includes a sha256 digest for immutable assets. Keep
	// this fallback for the four raw assets in Notes 1.1.x.
	return digest(binary)
}

func (c Client) Install(ctx context.Context, release Release) error {
	if release.Immutable != nil && !*release.Immutable {
		return fmt.Errorf("release %q is mutable and cannot be verified for self-update; download it manually from https://github.com/%s/releases/tag/%s", release.Tag, githubReleaseRepository, release.Tag)
	}
	c = c.defaults()
	if _, ok := supportedReleaseTargets[c.OS+"/"+c.Arch]; !ok {
		return fmt.Errorf("unsupported platform %s/%s", c.OS, c.Arch)
	}
	binary, sidecar, err := downloadForRuntime(release, c.OS, c.Arch)
	if err != nil {
		return err
	}
	expected, err := c.checksum(ctx, binary, sidecar)
	if err != nil {
		return err
	}
	target := c.Executable
	if target == "" {
		target, err = os.Executable()
		if err != nil {
			return fmt.Errorf("locate current executable: %w", err)
		}
	}
	if resolved, resolveErr := filepath.EvalSymlinks(target); resolveErr == nil {
		target = resolved
	}
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("stat current executable %q: %w", target, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("installed executable %q is not a regular file", target)
	}

	dir := filepath.Dir(target)
	tempDir, err := os.MkdirTemp(dir, ".notes-update-*")
	if err != nil {
		return replacementError(err, target, release.HTMLURL)
	}
	defer os.RemoveAll(tempDir)
	tempAsset := filepath.Join(tempDir, binary.Name)
	actual, err := c.downloadAsset(ctx, binary.URL, tempAsset)
	if err != nil {
		return fmt.Errorf("download release asset %q: %w", binary.Name, err)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("download release asset %q: %w", binary.Name, ctxErr)
	}
	if !strings.EqualFold(actual, expected) {
		return fmt.Errorf("checksum mismatch for %s: got %s want %s", binary.Name, actual, expected)
	}
	if err := c.VerifyAsset(ctx, release, binary, actual); err != nil {
		return fmt.Errorf("verify release asset attestation: %w", err)
	}

	installPath, err := extractReleaseBinary(tempAsset, binary.Name, c.OS)
	if err != nil {
		return fmt.Errorf("extract release asset %q: %w", binary.Name, err)
	}
	mode := info.Mode().Perm()
	if mode == 0 {
		mode = 0o755
	}
	if err := os.Chmod(installPath, mode); err != nil {
		return fmt.Errorf("mark downloaded binary executable: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.OS == "windows" {
		oldPath := target + ".old"
		_ = os.Remove(oldPath)
		if err := os.Rename(target, oldPath); err != nil {
			return replacementError(err, target, release.HTMLURL)
		}
		if err := os.Rename(installPath, target); err != nil {
			if rollbackErr := os.Rename(oldPath, target); rollbackErr != nil {
				return fmt.Errorf("replace current executable %q: %w (rollback failed: %v)", target, err, rollbackErr)
			}
			return fmt.Errorf("replace current executable %q: %w (previous executable restored)", target, err)
		}
	} else if err := os.Rename(installPath, target); err != nil {
		return replacementError(err, target, release.HTMLURL)
	}
	return nil
}

func (c Client) downloadAsset(ctx context.Context, endpoint, path string) (string, error) {
	const stage = "release asset download"
	started := time.Now()
	downloadContext, cancel := context.WithTimeout(ctx, defaultDownloadTimeout)
	defer cancel()
	body, err := c.request(downloadContext, stage, endpoint, started)
	if err != nil {
		return "", err
	}
	defer body.Close()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", stageFailure(stage, endpoint, "staging file", started, err)
	}
	defer file.Close()
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, maxDownload+1))
	// A server can close the response as cancellation arrives, in which
	// case Copy can see EOF instead of a context error.
	if ctxErr := downloadContext.Err(); ctxErr != nil {
		return "", stageFailure(stage, endpoint, "response body", started, ctxErr)
	}
	if err != nil {
		return "", stageFailure(stage, endpoint, "response body", started, err)
	}
	if written > maxDownload {
		return "", stageFailure(stage, endpoint, "response body", started, fmt.Errorf("release download too large"))
	}
	if err := file.Sync(); err != nil {
		return "", stageFailure(stage, endpoint, "staging file", started, err)
	}
	if ctxErr := downloadContext.Err(); ctxErr != nil {
		return "", stageFailure(stage, endpoint, "response body", started, ctxErr)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func parseSHA256File(content, assetName string) (string, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	unnamed := make([]string, 0, 1)
	for scanner.Scan() {
		checksum, name, ok := parseSHA256Line(scanner.Text())
		if !ok {
			continue
		}
		if name == "" {
			unnamed = append(unnamed, checksum)
		} else if name == assetName {
			return checksum, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	if len(unnamed) == 1 {
		return unnamed[0], nil
	}
	if len(unnamed) > 1 {
		return "", fmt.Errorf("checksum file contained multiple unnamed digests")
	}
	return "", fmt.Errorf("checksum for %s not found", assetName)
}

func parseSHA256Line(line string) (string, string, bool) {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) > 0 && isHexSHA256(fields[0]) {
		name := ""
		if len(fields) > 1 {
			name = strings.TrimPrefix(fields[len(fields)-1], "*")
		}
		return strings.ToLower(fields[0]), name, true
	}
	if idx := strings.LastIndex(line, "="); idx >= 0 {
		candidate := strings.TrimSpace(line[idx+1:])
		if isHexSHA256(candidate) {
			return strings.ToLower(candidate), "", true
		}
	}
	return "", "", false
}

func isHexSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func replacementError(err error, target, releaseURL string) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("cannot replace %s: %w; download %s and replace the binary manually", target, err, releaseURL)
	}
	return err
}
