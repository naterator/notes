package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/update"
)

func TestUpdateJSONReportsCheckAndInstall(t *testing.T) {
	const releaseTag = "9.8.7"
	payload := []byte("new binary")
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/naterator/notes/releases/tags/" + releaseTag:
			_ = json.NewEncoder(w).Encode(update.Release{
				Tag: releaseTag, HTMLURL: server.URL + "/release",
				Assets: []update.Asset{{Name: "notes-darwin-arm64", URL: server.URL + "/binary", Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(payload))}},
			})
		case "/binary":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	for _, check := range []bool{true, false} {
		target := filepath.Join(t.TempDir(), "notes")
		original := []byte("installed binary")
		if err := os.WriteFile(target, original, 0755); err != nil {
			t.Fatal(err)
		}
		var out, errOut bytes.Buffer
		app := New(strings.NewReader(""), &out, &errOut)
		app.updater = update.Client{
			HTTP: server.Client(), APIBase: server.URL, Executable: target, OS: "darwin", Arch: "arm64",
			VerifyAsset: func(context.Context, update.Release, update.Asset, string) error { return nil },
		}
		args := []string{"update", "--json", "--version", releaseTag}
		wantBytes := payload
		if check {
			args = append(args, "--check")
			wantBytes = original
		}
		if err := app.Execute(context.Background(), args); err != nil {
			t.Fatal(err)
		}
		var report struct {
			update.CheckResult
			Installed bool `json:"installed"`
		}
		if err := json.Unmarshal(out.Bytes(), &report); err != nil {
			t.Fatalf("expected one JSON result, got %q: %v", out.String(), err)
		}
		if !report.Available || report.Current != Version || report.Latest != releaseTag || report.URL != server.URL+"/release" || report.Installed != !check || errOut.Len() != 0 {
			t.Fatalf("check=%t: unexpected report %+v or stderr %q", check, report, errOut.String())
		}
		if saved, err := os.ReadFile(target); err != nil || !bytes.Equal(saved, wantBytes) {
			t.Fatalf("check=%t: binary = %q, error = %v", check, saved, err)
		}
	}
}

func TestUpdateJSONRateLimitReturnsDiagnosticsWithoutStdout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(server.Close)
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	app.updater = update.Client{HTTP: server.Client(), APIBase: server.URL}
	err := app.Execute(context.Background(), []string{"update", "--check", "--json"})
	if err == nil || ExitCode(err) != 1 || out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("429 check: err=%v exit=%d stdout=%q stderr=%q", err, ExitCode(err), out.String(), errOut.String())
	}
	message := err.Error()
	for _, want := range []string{"release metadata", "429", "rate limit", "retry after 2s", "Retry-After: 2"} {
		if !strings.Contains(message, want) {
			t.Fatalf("429 diagnostic %q missing %q", message, want)
		}
	}
	if !regexp.MustCompile(`after [0-9]+(\.[0-9]+)?(ns|µs|us|ms|s|m)`).MatchString(message) {
		t.Fatalf("429 diagnostic %q lacks elapsed time", message)
	}
}
