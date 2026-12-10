package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// EditFile opens a private draft, validates the edited settings, and replaces
// the original only if it has stayed unchanged. A failed edit that produced
// changes or could not be installed reports the path to its retained draft.
func EditFile(ctx context.Context, path string, edit func(draft string) error) error {
	target, err := configTarget(path)
	if err != nil {
		return err
	}
	original, existed, err := configSnapshot(target)
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "notes-config-edit-*")
	if err != nil {
		return err
	}
	keepDraft := false
	defer func() {
		if !keepDraft {
			_ = os.RemoveAll(dir)
		}
	}()
	draft := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(draft, original, 0600); err != nil {
		return err
	}
	retainDraft := func(err error) error {
		keepDraft = true
		return fmt.Errorf("%w. Config draft kept at %s", err, draft)
	}
	editErr := edit(draft)
	edited, readErr := os.ReadFile(draft)
	if editErr != nil {
		if readErr == nil && !bytes.Equal(original, edited) {
			return retainDraft(editErr)
		}
		return editErr
	}
	if readErr != nil {
		return readErr
	}
	raw, err := parseRawConfig(edited)
	if err != nil {
		return retainDraft(err)
	}
	if _, err := fileConfig(path, raw); err != nil {
		return retainDraft(err)
	}
	if bytes.Equal(original, edited) {
		return nil
	}
	err = withResolvedLock(ctx, target, func() error {
		currentTarget, err := configTarget(path)
		if err != nil {
			return err
		}
		if target != currentTarget {
			return ErrChanged
		}
		current, present, err := configSnapshot(target)
		if err != nil {
			return err
		}
		if present != existed || !bytes.Equal(current, original) {
			return ErrChanged
		}
		return writeConfigTarget(target, edited)
	})
	if err != nil {
		return retainDraft(err)
	}
	return nil
}

func configSnapshot(path string) (data []byte, present bool, err error) {
	data, err = os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}
