package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestChangePreservesRelativeAndAbsoluteConfigSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.toml")
	link := filepath.Join(dir, "link.toml")
	if err := Set(target, "theme", "nord"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.toml", link); err != nil {
		t.Fatal(err)
	}
	if err := Set(link, "theme", "gruvbox-dark"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config link was replaced: %v, mode %v", err, info.Mode())
	}
	if loaded, err := Load(target); err != nil || loaded.Theme != "gruvbox-dark" {
		t.Fatalf("target was not updated through relative link: %q, %v", loaded.Theme, err)
	}
	if err := Set(target, "theme", "solarized-light"); err != nil {
		t.Fatal(err)
	}
	if loaded, err := Load(link); err != nil || loaded.Theme != "solarized-light" {
		t.Fatalf("relative link no longer follows target: %q, %v", loaded.Theme, err)
	}
	absolute := filepath.Join(dir, "absolute.toml")
	if err := os.Symlink(target, absolute); err != nil {
		t.Fatal(err)
	}
	if err := Set(absolute, "theme", "catppuccin-mocha"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(absolute); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("absolute config link was replaced: %v, mode %v", err, info.Mode())
	}
}

func TestChangeReportsDanglingConfigSymlink(t *testing.T) {
	link := filepath.Join(t.TempDir(), "config.toml")
	if err := os.Symlink("missing.toml", link); err != nil {
		t.Fatal(err)
	}
	err := Set(link, "theme", "nord")
	if err == nil || !strings.Contains(err.Error(), "dangling") {
		t.Fatalf("dangling link error = %v", err)
	}
}

func TestChangeContextHonorsConfigLockCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := Set(path, "theme", "nord"); err != nil {
		t.Fatal(err)
	}
	lock, err := os.OpenFile(filepath.Join(dir, ".config.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = SetContext(ctx, path, "theme", "gruvbox-dark")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock wait error = %v", err)
	}
}

func TestUnsetMissingConfigDoesNotCreateLockOrConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "missing.toml")
	if err := Unset(path, "theme"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unset created config: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".config.lock")); !os.IsNotExist(err) {
		t.Fatalf("unset created lock: %v", err)
	}
	expected := StoredValue{Present: true, Value: "nord"}
	if _, err := Change(filepath.Join(dir, "other.toml"), "theme", "", true, &expected, nil); !errors.Is(err, ErrChanged) {
		t.Fatalf("missing config with present expectation returned %v", err)
	}
}

func TestDefaultCategoryUsesStoreCategoryPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "default_category", "work/"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Inspect(path, nil)
	if err != nil || snapshot.File.DefaultCategory != "work" {
		t.Fatalf("default category = %q, %v", snapshot.File.DefaultCategory, err)
	}
	if err := Set(path, "default_category", "."); err != nil {
		t.Fatal(err)
	}
	snapshot, err = Inspect(path, nil)
	if err != nil || snapshot.File.DefaultCategory != "." {
		t.Fatalf("root default category = %q, %v", snapshot.File.DefaultCategory, err)
	}
}
