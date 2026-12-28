package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

var elapsedPattern = regexp.MustCompile(`after [0-9]+(\.[0-9]+)?(ns|µs|us|ms|s|m)`)

func assertDiagnostic(t *testing.T, err error, stage string) string {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	message := err.Error()
	if !strings.Contains(message, stage) {
		t.Fatalf("error %q does not identify stage %q", message, stage)
	}
	if !elapsedPattern.MatchString(message) {
		t.Fatalf("error %q does not report elapsed time", message)
	}
	return message
}

func waitFor(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(5 * time.Second):
		t.Fatal(message)
	}
}

func waitError(t *testing.T, result <-chan error, message string) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal(message)
		return nil
	}
}

type signalReadCloser struct {
	io.ReadCloser
	once sync.Once
	read chan struct{}
}

func (b *signalReadCloser) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.once.Do(func() { close(b.read) })
	return n, err
}

type signalingTransport struct {
	base     http.RoundTripper
	bodyRead chan struct{}
}

func (t *signalingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	response, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if t.bodyRead != nil {
		response.Body = &signalReadCloser{ReadCloser: response.Body, read: t.bodyRead}
	}
	return response, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type cancelReadCloser struct {
	cancel context.CancelFunc
	err    error
}

func (b *cancelReadCloser) Read([]byte) (int, error) {
	b.cancel()
	return 0, b.err
}

func (b *cancelReadCloser) Close() error { return nil }

func TestUpdaterDiagnosticsPreferCancellationOverBodyReadError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Status:     "200 OK",
				Header:     make(http.Header),
				Body:       &cancelReadCloser{cancel: cancel, err: io.ErrUnexpectedEOF},
				Request:    req,
			}, nil
		})},
		APIBase: "http://127.0.0.1:1",
	}
	_, _, err := client.Check(ctx, "v1.0.0", "")
	message := assertDiagnostic(t, err, "release metadata")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("body cancellation read error did not retain cancellation: %v", err)
	}
	if !strings.Contains(message, "response body") || !strings.Contains(message, "canceled") || strings.Contains(message, "unexpected EOF") {
		t.Fatalf("body cancellation diagnostic = %q", message)
	}
}

func TestUpdaterDiagnosticsPreferCancellationOverHeaderError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	client := Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			close(started)
			<-req.Context().Done()
			return nil, io.ErrUnexpectedEOF
		})},
		APIBase: "http://127.0.0.1:1",
	}
	result := make(chan error, 1)
	go func() {
		_, _, err := client.Check(ctx, "v1.0.0", "")
		result <- err
	}()
	waitFor(t, started, "metadata header request did not start")
	cancel()
	err := waitError(t, result, "metadata header request did not return")
	message := assertDiagnostic(t, err, "release metadata")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("header cancellation transport error did not retain cancellation: %v", err)
	}
	if !strings.Contains(message, "response headers") || !strings.Contains(message, "canceled") || strings.Contains(message, "unexpected EOF") {
		t.Fatalf("header cancellation diagnostic = %q", message)
	}
}

func TestUpdaterDiagnosticsForStalledMetadata(t *testing.T) {
	t.Run("headers", func(t *testing.T) {
		requestStarted := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(requestStarted)
			<-r.Context().Done()
		}))
		defer server.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client := Client{HTTP: server.Client(), APIBase: server.URL}
		result := make(chan error, 1)
		go func() {
			_, _, err := client.Check(ctx, "v1.0.0", "")
			result <- err
		}()
		waitFor(t, requestStarted, "metadata request did not start")
		cancel()
		err := waitError(t, result, "stalled metadata headers did not return")
		message := assertDiagnostic(t, err, "release metadata")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled metadata headers lost cancellation: %v", err)
		}
		if !strings.Contains(message, "response headers") || !strings.Contains(message, "canceled") {
			t.Fatalf("stalled metadata headers diagnostic = %q", message)
		}
		if count := strings.Count(message, server.URL); count != 1 {
			t.Fatalf("stalled metadata diagnostic repeats endpoint %d times: %q", count, message)
		}
	})

	t.Run("body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{"))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			<-r.Context().Done()
		}))
		defer server.Close()
		bodyRead := make(chan struct{})
		client := Client{
			HTTP:    &http.Client{Transport: &signalingTransport{base: server.Client().Transport, bodyRead: bodyRead}},
			APIBase: server.URL,
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result := make(chan error, 1)
		go func() {
			_, _, err := client.Check(ctx, "v1.0.0", "")
			result <- err
		}()
		waitFor(t, bodyRead, "metadata body was not read")
		cancel()
		err := waitError(t, result, "stalled metadata body did not return")
		message := assertDiagnostic(t, err, "release metadata")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled metadata body lost cancellation: %v", err)
		}
		if !strings.Contains(message, "response body") || !strings.Contains(message, "canceled") {
			t.Fatalf("stalled metadata body diagnostic = %q", message)
		}
		if count := strings.Count(message, server.URL); count != 1 {
			t.Fatalf("stalled metadata body diagnostic repeats endpoint %d times: %q", count, message)
		}
	})
}

func TestUpdaterDiagnosticsForStalledAssetDownload(t *testing.T) {
	t.Run("headers", func(t *testing.T) {
		requestStarted := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(requestStarted)
			<-r.Context().Done()
		}))
		defer server.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		client := Client{HTTP: server.Client()}
		result := make(chan error, 1)
		go func() {
			_, err := client.downloadAsset(ctx, server.URL+"/binary?token=secret&signature=abc", filepath.Join(t.TempDir(), "asset"))
			result <- err
		}()
		waitFor(t, requestStarted, "asset download request did not start")
		cancel()
		err := waitError(t, result, "stalled asset download headers did not return")
		message := assertDiagnostic(t, err, "release asset download")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled asset headers lost cancellation: %v", err)
		}
		if !strings.Contains(message, "response headers") || !strings.Contains(message, "canceled") {
			t.Fatalf("stalled asset headers diagnostic = %q", message)
		}
		assertRedactedAssetEndpoint(t, message, server.URL)
	})

	t.Run("body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			if flusher, ok := w.(http.Flusher); ok {
				flusher.Flush()
			}
			<-r.Context().Done()
		}))
		defer server.Close()
		targetDir := t.TempDir()
		target := filepath.Join(targetDir, "notes")
		original := []byte("installed executable")
		if err := os.WriteFile(target, original, 0755); err != nil {
			t.Fatal(err)
		}
		bodyRead := make(chan struct{})
		client := Client{
			HTTP:       &http.Client{Transport: &signalingTransport{base: server.Client().Transport, bodyRead: bodyRead}},
			Executable: target,
			OS:         "darwin",
			Arch:       "arm64",
			VerifyAsset: func(context.Context, Release, Asset, string) error {
				return nil
			},
		}
		release := Release{
			Tag: "v1.3.6",
			Assets: []Asset{{
				Name:   "notes-darwin-arm64",
				URL:    server.URL + "/binary?token=secret&signature=abc",
				Digest: "sha256:" + strings.Repeat("0", 64),
			}},
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		result := make(chan error, 1)
		go func() {
			result <- client.Install(ctx, release)
		}()
		waitFor(t, bodyRead, "asset body was not read")
		cancel()
		err := waitError(t, result, "stalled asset download body did not return")
		message := assertDiagnostic(t, err, "release asset download")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("stalled asset body lost cancellation: %v", err)
		}
		if !strings.Contains(message, "response body") || !strings.Contains(message, "canceled") {
			t.Fatalf("stalled asset body diagnostic = %q", message)
		}
		assertRedactedAssetEndpoint(t, message, server.URL)
		kept, readErr := os.ReadFile(target)
		if readErr != nil || !bytes.Equal(kept, original) {
			t.Fatalf("stalled download changed executable: %q, %v", kept, readErr)
		}
		for _, entry := range mustReadDir(t, targetDir) {
			if strings.HasPrefix(entry.Name(), ".notes-update-") {
				t.Fatalf("stalled download left staging behind: %s", entry.Name())
			}
		}
	})
}

func assertRedactedAssetEndpoint(t *testing.T, message, serverURL string) {
	t.Helper()
	if !strings.Contains(message, "/binary") {
		t.Fatalf("asset diagnostic lost URL path: %q", message)
	}
	for _, leaked := range []string{"token=secret", "signature=abc", "?"} {
		if strings.Contains(message, leaked) {
			t.Fatalf("asset diagnostic leaked %q: %q", leaked, message)
		}
	}
	if count := strings.Count(message, serverURL); count != 1 {
		t.Fatalf("asset diagnostic repeats endpoint %d times: %q", count, message)
	}
}

func TestUpdaterDiagnosticsReportDeadlineTimeout(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	client := Client{
		HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		})},
		APIBase: server.URL,
	}
	_, _, err := client.Check(context.Background(), "v1.0.0", "")
	message := assertDiagnostic(t, err, "release metadata")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("deadline lost: %v", err)
	}
	if !strings.Contains(message, "response headers") || !strings.Contains(message, "timed out") {
		t.Fatalf("deadline diagnostic = %q", message)
	}
	endpoint := server.URL + "/repos/naterator/notes/releases/latest"
	if count := strings.Count(message, endpoint); count != 1 {
		t.Fatalf("deadline diagnostic repeats endpoint %d times: %q", count, message)
	}
}

func TestUpdaterDiagnosticsForMalformedMetadataJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"tag_name":`)
	}))
	defer server.Close()
	client := Client{HTTP: server.Client(), APIBase: server.URL}
	_, _, err := client.Check(context.Background(), "v1.0.0", "")
	message := assertDiagnostic(t, err, "release metadata")
	if !strings.Contains(message, "decode release metadata") {
		t.Fatalf("malformed metadata diagnostic = %q", message)
	}
	endpoint := server.URL + "/repos/naterator/notes/releases/latest"
	if count := strings.Count(message, endpoint); count != 1 {
		t.Fatalf("malformed metadata diagnostic repeats endpoint %d times: %q", count, message)
	}
}

func TestUpdaterDiagnosticsForHTTPStatusRetryHints(t *testing.T) {
	handler := func(status int, headers map[string]string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			for key, value := range headers {
				w.Header().Set(key, value)
			}
			w.WriteHeader(status)
		}
	}
	cases := []struct {
		name        string
		status      int
		headers     map[string]string
		rateLimited bool
		want        []string
		absent      []string
	}{
		{
			name:        "403 without rate limit evidence",
			status:      http.StatusForbidden,
			headers:     map[string]string{"X-Request-Id": "example"},
			rateLimited: false,
			absent:      []string{"rate limit", "retry after", "Retry-After"},
		},
		{
			name:        "403 with remaining budget and future reset",
			status:      http.StatusForbidden,
			headers:     map[string]string{"X-RateLimit-Remaining": "59", "X-RateLimit-Reset": strconv.FormatInt(time.Now().Add(95*time.Second).Unix(), 10)},
			rateLimited: false,
			absent:      []string{"rate limit", "retry after", "Retry-After", "X-RateLimit-Reset"},
		},
		{
			name:        "404 with remaining budget and future reset",
			status:      http.StatusNotFound,
			headers:     map[string]string{"X-RateLimit-Remaining": "59", "X-RateLimit-Reset": strconv.FormatInt(time.Now().Add(95*time.Second).Unix(), 10)},
			rateLimited: false,
			absent:      []string{"rate limit", "retry after", "Retry-After", "X-RateLimit-Reset"},
		},
		{
			name:        "403 with exhausted rate limit reset",
			status:      http.StatusForbidden,
			headers:     map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(time.Now().Add(95*time.Second).Unix(), 10)},
			rateLimited: true,
			want:        []string{"rate limit", "retry after", "X-RateLimit-Reset"},
		},
		{
			name:        "403 with retry after and remaining budget",
			status:      http.StatusForbidden,
			headers:     map[string]string{"X-RateLimit-Remaining": "10", "Retry-After": "7"},
			rateLimited: true,
			want:        []string{"rate limit", "retry after 7s", "Retry-After: 7"},
		},
		{
			name:        "429 with retry after",
			status:      http.StatusTooManyRequests,
			headers:     map[string]string{"Retry-After": "120"},
			rateLimited: true,
			want:        []string{"429", "rate limit", "retry after 2m0s", "Retry-After: 120"},
		},
		{
			name:        "429 with HTTP date retry after",
			status:      http.StatusTooManyRequests,
			headers:     map[string]string{"Retry-After": time.Now().Add(90 * time.Second).UTC().Format(http.TimeFormat)},
			rateLimited: true,
			want:        []string{"429", "rate limit", "retry after", "Retry-After:"},
		},
		{
			name:        "429 without retry headers",
			status:      http.StatusTooManyRequests,
			headers:     nil,
			rateLimited: true,
			want:        []string{"429", "rate limit", "retry later"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(handler(tc.status, tc.headers))
			defer server.Close()
			client := Client{HTTP: server.Client(), APIBase: server.URL}
			_, _, err := client.Check(context.Background(), "v1.0.0", "")
			message := assertDiagnostic(t, err, "release metadata")
			var statusErr *httpStatusError
			if !errors.As(err, &statusErr) {
				t.Fatalf("status error type lost: %v", err)
			}
			if statusErr.StatusCode != tc.status || statusErr.RateLimited != tc.rateLimited {
				t.Fatalf("status error = %+v", statusErr)
			}
			if !strings.Contains(message, fmt.Sprintf("%d", tc.status)) {
				t.Fatalf("error %q does not name HTTP %d", message, tc.status)
			}
			for _, want := range tc.want {
				if !strings.Contains(message, want) {
					t.Fatalf("error %q does not contain %q", message, want)
				}
			}
			for _, absent := range tc.absent {
				if strings.Contains(message, absent) {
					t.Fatalf("error %q unexpectedly contains %q", message, absent)
				}
			}
			endpoint := server.URL + "/repos/naterator/notes/releases/latest"
			if count := strings.Count(message, endpoint); count != 1 {
				t.Fatalf("error repeats endpoint %d times: %q", count, message)
			}
		})
	}
}

func TestRetryAfterParserRejectsUnusableValues(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, value := range []string{"", "-3", "soon", "999999999999999999999999"} {
		if _, ok := parseRetryAfter(value, now); ok {
			t.Fatalf("parseRetryAfter(%q) accepted unusable value", value)
		}
	}
	if delay, ok := parseRetryAfter("0", now); !ok || delay != 0 {
		t.Fatalf("parseRetryAfter(0) = %v, %v", delay, ok)
	}
	if delay, ok := parseRetryAfter(now.Add(45*time.Second).UTC().Format(http.TimeFormat), now); !ok || delay != 45*time.Second {
		t.Fatalf("parseRetryAfter(date) = %v, %v", delay, ok)
	}
}
