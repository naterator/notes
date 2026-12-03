package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/naterator/notes/internal/config"
)

func TestCLIConfigSetPreservesSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "config.toml")
	target := filepath.Join(dir, "real.toml")
	if err := config.Set(target, "theme", "nord"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(target, filepath.Join(dir, "settings.toml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("settings.toml", link); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, "", "--config", link, "config", "set", "theme", "gruvbox-dark"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("CLI replaced config symlink: %v, mode %v", err, info.Mode())
	}
	loaded, err := config.Load(link)
	if err != nil || loaded.Theme != "gruvbox-dark" {
		t.Fatalf("CLI did not update symlink target: %q, %v", loaded.Theme, err)
	}
}
