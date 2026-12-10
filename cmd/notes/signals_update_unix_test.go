//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/naterator/notes/internal/update"
)

func TestTerminationCleansUpPartialCLIUpdate(t *testing.T) {
	const tag = "9.8.7"
	dir := t.TempDir()
	target := filepath.Join(dir, "notes")
	const original = "original executable"
	if err := os.WriteFile(target, []byte(original), 0755); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/naterator/notes/releases/tags/" + tag:
			_ = json.NewEncoder(w).Encode(update.Release{
				Tag: tag, Assets: []update.Asset{{
					Name: "notes-darwin-arm64", URL: server.URL + "/binary",
					Digest: "sha256:" + strings.Repeat("0", 64),
				}},
			})
		case "/binary":
			_, _ = io.WriteString(w, "partial binary")
			w.(http.Flusher).Flush()
			close(started)
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	signalContext, stop := configureSignals()
	defer stop()
	ctx, cancel := context.WithTimeout(signalContext, 10*time.Second)
	defer cancel()
	app := New(strings.NewReader(""), io.Discard, io.Discard)
	app.updater = update.Client{
		HTTP: server.Client(), APIBase: server.URL, Executable: target,
		OS: "darwin", Arch: "arm64",
	}
	finished := make(chan error, 1)
	go func() { finished <- app.Execute(ctx, []string{"update", "--version", tag}) }()
	select {
	case <-started:
	case err := <-finished:
		t.Fatalf("update terminated before the download started: %v", err)
	case <-ctx.Done():
		t.Fatal("update download did not start")
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("interrupted command returned %v, want context canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("interrupted command did not return")
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != original {
		t.Fatalf("installed executable = %q, %v", got, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "notes" {
		t.Fatalf("unexpected files left after the interrupted update: %v, %v", entries, err)
	}
}
