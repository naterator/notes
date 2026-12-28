//go:build !plan9

package tui

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func selectAutoSyncSettingRow(m *Model) bool {
	for i, row := range m.Settings.rows() {
		if row.Key == "git.auto_sync" {
			m.Settings.Selected = i
			return true
		}
	}
	return false
}

func TestAutoSyncSettingHintReadableInSettingsView(t *testing.T) {
	for _, width := range []int{80, 100} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			m := settingsFixture(t, "vim")
			m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
			settingsCmd(t, m, m.openSettings(false))
			if !selectAutoSyncSettingRow(m) {
				t.Fatal("Settings home does not list git.auto_sync")
			}
			timing := settingFor("git.auto_sync").Timing
			if timing == "" {
				t.Fatal("git.auto_sync has no timing hint")
			}
			assertHint := func(view string) {
				t.Helper()
				flat := strings.Join(strings.Fields(ansi.Strip(view)), " ")
				if !strings.Contains(flat, timing) {
					t.Fatalf("width %d Settings view clipped %q:\n%s", width, timing, view)
				}
			}
			assertHint(m.View().Content)
			settingsPress(t, m, tea.KeyEnter, "", 0)
			if m.Settings.View != "picker" {
				t.Fatalf("git.auto_sync did not open its picker: %q", m.Settings.View)
			}
			assertHint(m.View().Content)
		})
	}
}

func TestAutoSyncSettingTimingAndToggleWhileSettingsOpen(t *testing.T) {
	m := settingsFixture(t, "vim")
	settingsCmd(t, m, m.openSettings(false))

	detail := strings.Join(m.settingDetail("git.auto_sync"), "\n")
	if timing := settingFor("git.auto_sync").Timing; timing == "" || !strings.Contains(detail, timing) {
		t.Fatalf("git.auto_sync settings hint = %q, actual %q", detail, timing)
	}

	// Enable automatic sync from Settings. Saving returns to the Settings home
	// list instead of closing the dialog.
	settingsSelect(m, "git.auto_sync")
	settingsPress(t, m, tea.KeyEnter, "", 0)
	if m.Settings.View != "picker" {
		t.Fatalf("git.auto_sync did not open its picker: %q", m.Settings.View)
	}
	settingsSelect(m, "true")
	settingsPress(t, m, tea.KeyEnter, "", 0)
	if !m.Config.Git.AutoSync || m.Overlay != "settings" || m.Settings == nil || m.Settings.View != "home" {
		t.Fatalf("enabling auto sync: auto=%t overlay=%q view=%q", m.Config.Git.AutoSync, m.Overlay, m.Settings.View)
	}

	// The next eligible check runs behind the open Settings dialog.
	now := time.Now()
	m.Update(tickMsg(now))
	if !m.SyncRunning || m.Overlay != "settings" {
		t.Fatalf("enabled automatic sync did not start behind Settings: running=%t overlay=%q", m.SyncRunning, m.Overlay)
	}

	// Disabling auto sync while the sync is in flight must not cancel it.
	originalCancel := m.SyncCancel
	if originalCancel == nil {
		t.Fatal("in-flight sync has no cancel function")
	}
	canceled := false
	m.SyncCancel = func() {
		canceled = true
		originalCancel()
	}
	if !selectAutoSyncSettingRow(m) {
		t.Fatal("Settings home no longer lists git.auto_sync")
	}
	settingsPress(t, m, tea.KeyEnter, "", 0)
	if m.Settings.View != "picker" {
		t.Fatalf("git.auto_sync did not open its picker again: %q", m.Settings.View)
	}
	settingsSelect(m, "false")
	settingsPress(t, m, tea.KeyEnter, "", 0)
	if m.Config.Git.AutoSync || m.Overlay != "settings" {
		t.Fatalf("disabling auto sync: auto=%t overlay=%q", m.Config.Git.AutoSync, m.Overlay)
	}
	if canceled {
		t.Fatal("disabling automatic sync canceled the in-flight sync")
	}
	if !m.SyncRunning || m.SyncCancel == nil {
		t.Fatalf("disabling automatic sync cleared in-flight state: running=%t", m.SyncRunning)
	}

	// A tick with automatic sync off does not disturb or replace the worker.
	m.Update(tickMsg(now.Add(time.Second)))
	if !m.SyncRunning || canceled {
		t.Fatalf("tick after disabling auto sync disturbed in-flight work: running=%t canceled=%t", m.SyncRunning, canceled)
	}
	originalCancel()
	m.Update(syncMsg{})
	if m.SyncRunning || m.SyncCancel != nil {
		t.Fatalf("in-flight sync did not finish normally: running=%t", m.SyncRunning)
	}

	// Once off, later ticks no longer start automatic syncs.
	m.Update(tickMsg(now.Add(2 * time.Second)))
	if m.SyncRunning {
		t.Fatal("automatic sync started after it was disabled")
	}
}
