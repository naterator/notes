package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCheckAndVerifiedReplacement(t *testing.T) {
	name := "notes-darwin-arm64"
	payload := []byte("new binary")
	sum := sha256.Sum256(payload)
	bad := false
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/naterator/notes/releases/latest", "/repos/naterator/notes/releases/tags/v1.1.0":
			_ = json.NewEncoder(w).Encode(Release{Tag: "v1.1.0", Assets: []Asset{{Name: name, URL: server.URL + "/binary", Digest: "sha256:" + hex.EncodeToString(sum[:])}}})
		case "/binary":
			if bad {
				_, _ = w.Write([]byte("tampered binary"))
			} else {
				_, _ = w.Write(payload)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	target := filepath.Join(t.TempDir(), "notes")
	if err := os.WriteFile(target, []byte("original"), 0755); err != nil {
		t.Fatal(err)
	}
	downloadDir := t.TempDir()
	t.Setenv("TMPDIR", downloadDir)
	c := Client{HTTP: server.Client(), APIBase: server.URL, Executable: target, OS: "darwin", Arch: "arm64", VerifyAsset: func(context.Context, Release, Asset, string) error { return nil }}
	result, release, err := c.Check(context.Background(), "v1.0.0", "")
	if err != nil || !result.Available {
		t.Fatalf("check: %+v %v", result, err)
	}
	unchanged, _, err := c.Check(context.Background(), "v1.1.0", "")
	if err != nil || unchanged.Available {
		t.Fatalf("same release should not update: %+v %v", unchanged, err)
	}
	selected, _, err := c.Check(context.Background(), "v2.0.0", "v1.1.0")
	if err != nil || !selected.Available {
		t.Fatalf("explicit release was not selected: %+v %v", selected, err)
	}
	if _, _, err = c.Check(context.Background(), "v1.0.0", "../bad"); err == nil {
		t.Fatal("invalid requested tag accepted")
	}
	bad = true
	if err = c.Install(context.Background(), release); err == nil {
		t.Fatal("binary with wrong digest accepted")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "original" {
		t.Fatal("replacement occurred before verification")
	}
	bad = false
	rejected := c
	verifyErr := errors.New("untrusted release attestation")
	rejected.VerifyAsset = func(context.Context, Release, Asset, string) error { return verifyErr }
	if err = rejected.Install(context.Background(), release); !errors.Is(err, verifyErr) {
		t.Fatalf("install error = %v, want attestation rejection", err)
	}
	if kept, err := os.ReadFile(target); err != nil || string(kept) != "original" {
		t.Fatalf("attestation rejection changed installed executable: %q, %v", kept, err)
	}
	if err = c.Install(context.Background(), release); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(target)
	if string(b) != "new binary" {
		t.Fatal("verified binary not installed")
	}
	entries, err := os.ReadDir(downloadDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "notes-update-") {
			t.Fatalf("download staging directory was not removed: %s", entry.Name())
		}
	}
	for _, entry := range mustReadDir(t, filepath.Dir(target)) {
		if strings.HasPrefix(entry.Name(), ".notes-update-") {
			t.Fatalf("executable staging directory was not removed: %s", entry.Name())
		}
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		lockedDir := filepath.Join(t.TempDir(), "read-only")
		if err := os.Mkdir(lockedDir, 0700); err != nil {
			t.Fatal(err)
		}
		lockedTarget := filepath.Join(lockedDir, "notes")
		if err := os.WriteFile(lockedTarget, []byte("keep original"), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockedDir, 0500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(lockedDir, 0700)
		locked := c
		locked.Executable = lockedTarget
		if err := locked.Install(context.Background(), release); err == nil {
			t.Fatal("replacement unexpectedly succeeded in read-only directory")
		}
		kept, err := os.ReadFile(lockedTarget)
		if err != nil || string(kept) != "keep original" {
			t.Fatalf("replacement failure damaged original: %q, %v", kept, err)
		}
	}
	release.Assets[0].Digest = ""
	if err = c.Install(context.Background(), release); err == nil {
		t.Fatal("binary without a digest accepted")
	}
	b, _ = os.ReadFile(target)
	if string(b) != "new binary" {
		t.Fatal("missing digest changed installed binary")
	}
}

func TestInstallRejectsMutableReleaseBeforeDownload(t *testing.T) {
	immutable := false
	release := Release{Tag: "1.1.3", Immutable: &immutable}
	err := (Client{}).Install(context.Background(), release)
	if err == nil || !strings.Contains(err.Error(), "release \"1.1.3\" is mutable") {
		t.Fatalf("install error = %v, want manual download guidance for a mutable release", err)
	}
}

func mustReadDir(t *testing.T, path string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestUnprefixedReleaseTag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/naterator/notes/releases/latest" && r.URL.Path != "/repos/naterator/notes/releases/tags/1.0.0" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(Release{Tag: "1.0.0"})
	}))
	defer server.Close()
	client := Client{HTTP: server.Client(), APIBase: server.URL}
	for _, current := range []string{"1.0.0", "v1.0.0"} {
		result, _, err := client.Check(context.Background(), current, "")
		if err != nil || result.Available {
			t.Fatalf("same release %q should not update: %+v %v", current, result, err)
		}
	}
	result, release, err := client.Check(context.Background(), "v0.9.0", "1.0.0")
	if err != nil || !result.Available || release.Tag != "1.0.0" {
		t.Fatalf("unprefixed release was not selected: %+v %+v %v", result, release, err)
	}
	result, release, err = client.Check(context.Background(), "v0.9.0", "v1.0.0")
	if err != nil || !result.Available || release.Tag != "1.0.0" {
		t.Fatalf("prefixed spelling did not fall back to the published tag: %+v %+v %v", result, release, err)
	}
}

func TestValidVersion(t *testing.T) {
	for _, version := range []string{"1.2.3", "v1.2.3"} {
		if !ValidVersion(version) {
			t.Fatalf("ValidVersion(%q) = false", version)
		}
	}
	for _, version := range []string{"1.2", "1.2.3-beta.1", "vv1.2.3", "../1.2.3"} {
		if ValidVersion(version) {
			t.Fatalf("ValidVersion(%q) = true", version)
		}
	}
}

func TestExplicitReleaseRejectsWrongTag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/naterator/notes/releases/tags/1.0.0" {
			_ = json.NewEncoder(w).Encode(Release{Tag: "1.0.1"})
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()
	client := Client{HTTP: server.Client(), APIBase: server.URL}
	if _, _, err := client.Check(context.Background(), "1.0.0", "1.0.0"); err == nil || !strings.Contains(err.Error(), "instead of requested") {
		t.Fatalf("wrong explicit tag was accepted: %v", err)
	}
}

func TestPermissionErrorGivesManualReplacement(t *testing.T) {
	message := replacementError(fs.ErrPermission, "/usr/local/bin/notes", "https://github.com/naterator/notes/releases/tag/v1.0.0")
	if message == nil || !strings.Contains(message.Error(), "replace the binary manually") || !strings.Contains(message.Error(), "/releases/tag/v1.0.0") {
		t.Fatalf("permission hint: %v", message)
	}
}
func TestReleaseErrorsAndUnsupportedTarget(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	c := Client{HTTP: server.Client(), APIBase: server.URL, OS: "darwin", Arch: "arm64"}
	if _, _, err := c.Check(context.Background(), "v1.0.0", ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("HTTP failure was not reported: %v", err)
	}
	c.OS = "aix"
	if err := c.Install(context.Background(), Release{Tag: "v1.0.0"}); err == nil || !strings.Contains(err.Error(), "unsupported platform") {
		t.Fatalf("unsupported platform was accepted: %v", err)
	}
	c.OS = "linux"
	if err := c.Install(context.Background(), Release{Tag: "v1.0.0"}); err == nil || !strings.Contains(err.Error(), "lacks") {
		t.Fatalf("missing target asset was accepted: %v", err)
	}
}
func TestBinaryDownloadIsBoundedOnDisk(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := bytes.Repeat([]byte{'x'}, 64<<10)
		for i := 0; i <= maxDownload/len(chunk); i++ {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "notes-linux-amd64")
	client := Client{HTTP: server.Client()}
	if _, err := client.downloadAsset(context.Background(), server.URL, path); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("unbounded binary download: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxDownload+1 {
		t.Fatalf("download exceeded size bound: %v, %v", info, err)
	}
}

func TestInstallCancellationDuringSlowDownloadPreservesExecutableAndCleansStaging(t *testing.T) {
	targetDir := t.TempDir()
	target := filepath.Join(targetDir, "notes")
	original := []byte("original executable\x00\n")
	if err := os.WriteFile(target, original, 0755); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	bodyStopped := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/binary" {
			http.NotFound(w, r)
			return
		}
		close(started)
		_, _ = w.Write([]byte("partial download"))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-r.Context().Done()
		close(bodyStopped)
	}))
	defer server.Close()

	client := Client{
		HTTP:       server.Client(),
		Executable: target,
		OS:         "darwin",
		Arch:       "arm64",
		VerifyAsset: func(context.Context, Release, Asset, string) error {
			return nil
		},
	}
	release := Release{
		Tag: "v1.3.1",
		Assets: []Asset{{
			Name:   "notes-darwin-arm64",
			URL:    server.URL + "/binary",
			Digest: "sha256:" + strings.Repeat("0", 64),
		}},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	installErr := make(chan error, 1)
	go func() {
		installErr <- client.Install(ctx, release)
	}()
	select {
	case <-started:
		cancel()
	case <-time.After(5 * time.Second):
		t.Fatal("download did not start")
	}

	var err error
	select {
	case err = <-installErr:
	case <-time.After(5 * time.Second):
		t.Fatal("canceled download did not return")
	}
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("Install error = %v, want context cancellation", err)
	}
	select {
	case <-bodyStopped:
	case <-time.After(5 * time.Second):
		t.Fatal("slow download handler did not observe cancellation")
	}

	kept, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept, original) {
		t.Fatalf("canceled update changed installed executable: %q, want %q", kept, original)
	}
	for _, entry := range mustReadDir(t, targetDir) {
		if strings.HasPrefix(entry.Name(), ".notes-update-") {
			t.Fatalf("download staging directory was not removed: %s", entry.Name())
		}
	}
}

func TestParseSHA256FileSupportsNamedAndBSDChecksums(t *testing.T) {
	const checksum = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	tests := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "gnu filename",
			content: checksum + "  notes-linux-amd64\n",
			want:    checksum,
		},
		{
			name:    "gnu binary filename",
			content: checksum + " *notes-linux-amd64\n",
			want:    checksum,
		},
		{
			name:    "bsd output",
			content: "SHA256 (notes-linux-amd64) = " + checksum + "\n",
			want:    checksum,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseSHA256File(test.content, "notes-linux-amd64")
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("checksum = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseSHA256FileRejectsAmbiguousUnnamedChecksums(t *testing.T) {
	const first = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	const second = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	content := first + "\n" + second + "\n"
	if _, err := parseSHA256File(content, "notes-linux-amd64"); err == nil || !strings.Contains(err.Error(), "multiple unnamed digests") {
		t.Fatalf("ambiguous checksum file accepted: %v", err)
	}
}
