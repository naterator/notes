package update

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gzipBytes(t *testing.T, body []byte) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := gzip.NewWriter(&output)
	if _, err := writer.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func zipBytes(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	entry, err := writer.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func TestDownloadForRuntimePrefersCompressedAssets(t *testing.T) {
	asset := func(name string) Asset { return Asset{Name: name, URL: "https://example.test/" + name} }
	release := Release{Assets: []Asset{
		asset("notes-linux-amd64"),
		asset("notes-linux-amd64.sha256"),
		asset("notes-linux-amd64.gz"),
		asset("notes-linux-amd64.gz.sha256"),
	}}
	binary, checksum, err := downloadForRuntime(release, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if binary.Name != "notes-linux-amd64.gz" || checksum.Name != "notes-linux-amd64.gz.sha256" {
		t.Fatalf("selected %q and %q", binary.Name, checksum.Name)
	}
}

func TestDownloadForRuntimeFallsBackWhenCompressedChecksumIsMissing(t *testing.T) {
	asset := func(name string) Asset { return Asset{Name: name, URL: "https://example.test/" + name} }
	release := Release{Assets: []Asset{
		asset("notes-linux-amd64.gz"),
		asset("notes-linux-amd64"),
		asset("notes-linux-amd64.sha256"),
	}}
	binary, checksum, err := downloadForRuntime(release, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if binary.Name != "notes-linux-amd64" || checksum.Name != "notes-linux-amd64.sha256" {
		t.Fatalf("selected %q and %q, want raw asset and checksum", binary.Name, checksum.Name)
	}

	// A checksum entry whose URL is empty is not usable. The raw asset remains
	// installable because immutable GitHub assets carry an API digest.
	release.Assets[2].URL = ""
	binary, checksum, err = downloadForRuntime(release, "linux", "amd64")
	if err != nil {
		t.Fatal(err)
	}
	if binary.Name != "notes-linux-amd64" || checksum.URL != "" {
		t.Fatalf("selected %q and checksum %q, want raw asset with digest fallback", binary.Name, checksum.Name)
	}
}

func TestExtractReleaseArchives(t *testing.T) {
	body := []byte("test binary")
	t.Run("gzip", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "notes-linux-amd64.gz")
		if err := os.WriteFile(path, gzipBytes(t, body), 0600); err != nil {
			t.Fatal(err)
		}
		extracted, err := extractReleaseBinary(path, "notes-linux-amd64.gz", "linux")
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(extracted)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("extracted %q, %v", got, err)
		}
	})
	t.Run("zip", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "notes-windows-amd64.zip")
		if err := os.WriteFile(path, zipBytes(t, "notes.exe", body), 0600); err != nil {
			t.Fatal(err)
		}
		extracted, err := extractReleaseBinary(path, "notes-windows-amd64.zip", "windows")
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(extracted)
		if err != nil || !bytes.Equal(got, body) {
			t.Fatalf("extracted %q, %v", got, err)
		}
	})
}

func TestZipArchiveRejectsUnexpectedFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "notes-windows-amd64.zip")
	if err := os.WriteFile(path, zipBytes(t, "../notes.exe", []byte("unsafe")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := extractReleaseBinary(path, "notes-windows-amd64.zip", "windows"); err == nil || !strings.Contains(err.Error(), "must contain only") {
		t.Fatalf("unexpected error %v", err)
	}
}
