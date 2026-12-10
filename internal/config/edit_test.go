package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditFileRetainsInvalidDraftAndRepairsConfig(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "config.toml")
	invalid := "[git\nauto_sync = false\n"
	if err := os.WriteFile(path, []byte("theme = 'arctic'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var draft string
	err := EditFile(ctx, path, func(name string) error {
		draft = name
		return os.WriteFile(name, []byte(invalid), 0600)
	})
	if draft != "" {
		t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(draft)) })
	}
	if err == nil || !strings.Contains(err.Error(), draft) {
		t.Fatalf("invalid edit did not report a draft: %v", err)
	}
	if got, err := os.ReadFile(draft); err != nil || string(got) != invalid {
		t.Fatalf("draft = %q, error %v", got, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "theme = 'arctic'\n" {
		t.Fatalf("original = %q, error %v", got, err)
	}
	if err := os.WriteFile(path, []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	valid := "# keep this comment\ntheme = 'nord'\n"
	if err := EditFile(ctx, path, func(name string) error {
		return os.WriteFile(name, []byte(valid), 0600)
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != valid {
		t.Fatalf("repaired config = %q, error %v", got, err)
	}
}

func TestEditFileRefusesConcurrentChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "theme", "arctic"); err != nil {
		t.Fatal(err)
	}
	var draft string
	err := EditFile(context.Background(), path, func(name string) error {
		draft = name
		if err := Set(path, "theme", "nord"); err != nil {
			return err
		}
		return os.WriteFile(name, []byte("theme = 'paper'\n"), 0600)
	})
	if draft != "" {
		t.Cleanup(func() { _ = os.RemoveAll(filepath.Dir(draft)) })
	}
	if !errors.Is(err, ErrChanged) || !strings.Contains(err.Error(), draft) {
		t.Fatalf("concurrent edit = %v", err)
	}
	file, err := Inspect(path, nil)
	if err != nil || file.File.Theme != "nord" {
		t.Fatalf("saved theme = %q, error %v", file.File.Theme, err)
	}
}
