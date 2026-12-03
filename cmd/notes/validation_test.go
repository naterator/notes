package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type forbiddenInput struct{ t *testing.T }

func (in forbiddenInput) Read([]byte) (int, error) {
	in.t.Fatal("invalid command tried to read stdin")
	return 0, io.EOF
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUsageErrorsPrecedeIO(t *testing.T) {
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid command made an HTTP request")
		return nil, nil
	})
	base := t.TempDir()
	cfg := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "missing")
	for _, args := range [][]string{
		{"unknown"}, {"show"}, {"list", "--limit", "oops"}, {"list", "-Z"},
		{"list", "--limit"}, {"categories", "typo"}, {"journal", "--date", "2026-02-30"},
		{"journal", "add", "--date", "bad", "--stdin"}, {"journal", "add", "--stdin", "--section", "wrong"},
		{"new", " ", "--stdin"}, {"new", "title", "--tag", "bad tag", "--stdin"},
		{"new", "title", "--path", "../outside.md", "--stdin"}, {"new", "title", "--category", "../outside", "--stdin"},
		{"find", "hello", "--category", "../outside"}, {"tags", "add", "note.md", "bad tag"},
		{"config", "set", "git.timeout", "bad"}, {"config", "unset", "bad.key"},
		{"update"}, {"update", "--check", "--version", "wrong"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			app := New(forbiddenInput{t}, &stdout, &stderr)
			err := app.Execute(t.Context(), append([]string{"--config", cfg, "--repo", repo}, args...))
			if ExitCode(err) != 2 || stdout.Len() != 0 {
				t.Fatalf("exit %d, stdout %q, error %v", ExitCode(err), stdout.String(), err)
			}
		})
	}
	if _, err := os.Stat(repo); !os.IsNotExist(err) {
		t.Fatalf("invalid command touched the notebook: %v", err)
	}
}

func TestConfigFailuresAreOperational(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfg, []byte("[broken"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"list"}, {"config", "set", "theme", "default"}, {"config", "unset", "theme"}} {
		out, err := run(t, "", append([]string{"--config", cfg}, args...)...)
		if ExitCode(err) != 1 || out != "" {
			t.Fatalf("%v: exit %d, stdout %q, error %v", args, ExitCode(err), out, err)
		}
	}
}

func TestDevelopmentUpdateCheck(t *testing.T) {
	oldTransport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	requests := 0
	http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.Path != "/repos/naterator/notes/releases/latest" {
			t.Fatalf("unexpected endpoint %s", req.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"1.2.3"}`))}, nil
	})
	cfg := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfg, []byte("[broken"), 0600); err != nil {
		t.Fatal(err)
	}
	originalVersion := Version
	t.Cleanup(func() { Version = originalVersion })
	for _, version := range []string{"dev", "dev-abc123"} {
		Version = version
		for _, args := range [][]string{{"update"}, {"update", "--check", "--version", "bad"}} {
			out, err := run(t, "", append([]string{"--config", cfg}, args...)...)
			if ExitCode(err) != 2 || out != "" || requests != 0 {
				t.Fatalf("invalid update: exit %d, %d requests, stdout %q", ExitCode(err), requests, out)
			}
		}
	}
	for i, flag := range []string{"--check", "--dry-run"} {
		var stdout bytes.Buffer
		err := New(strings.NewReader(""), &stdout, io.Discard).Execute(context.Background(), []string{"--config", cfg, "update", flag})
		if err != nil || requests != i+1 || !strings.Contains(stdout.String(), "latest: 1.2.3") {
			t.Fatalf("%s: %v, %d requests, stdout %q", flag, err, requests, stdout.String())
		}
	}
}
