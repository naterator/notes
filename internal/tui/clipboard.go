//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

const clipboardTimeout = time.Second

type clipboardCopyDone struct{ err error }

func remoteSession() bool { return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" }

func copyToClipboard(ctx context.Context, mode, text string) tea.Cmd {
	if mode == "off" {
		return nil
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	osc := tea.SetClipboard(text)
	if remoteSession() || mode == "osc52" {
		return osc
	}
	return tea.Batch(osc, func() tea.Msg {
		_, err := clipboardProcess(ctx, false, text)
		return clipboardCopyDone{err: err}
	})
}

func readSystemClipboard(ctx context.Context, mode string) (string, error) {
	switch {
	case mode == "off":
		return "", errors.New("Clipboard is disabled")
	case remoteSession():
		return "", errors.New("Clipboard paste is unavailable over SSH. Use your terminal’s paste command")
	case mode == "osc52":
		return "", errors.New("Clipboard paste is unavailable in OSC 52 mode. Use your terminal’s paste command")
	}
	return clipboardProcess(ctx, true, "")
}

func clipboardProcess(parent context.Context, read bool, data string) (string, error) {
	for _, args := range clipboardCommands(read) {
		path, err := exec.LookPath(args[0])
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(parent, clipboardTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, path, args[1:]...)
		cmd.WaitDelay = clipboardTimeout
		cmd.Stdin = strings.NewReader(data)
		out, err := cmd.Output()
		if err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			return "", fmt.Errorf("%s: %w", args[0], err)
		}
		return string(out), nil
	}
	return "", errors.New("No local clipboard helper is available")
}

func clipboardCommands(read bool) [][]string {
	switch runtime.GOOS {
	case "darwin":
		if read {
			return [][]string{{"pbpaste"}}
		}
		return [][]string{{"pbcopy"}}
	case "windows":
		if read {
			return [][]string{{"powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; [Console]::Write((Get-Clipboard -Raw))"}}
		}
		return [][]string{{"clip.exe"}}
	}
	var commands [][]string
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if read {
			commands = append(commands, []string{"wl-paste", "--no-newline"})
		} else {
			commands = append(commands, []string{"wl-copy"})
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if read {
			commands = append(commands, []string{"xclip", "-selection", "clipboard", "-o"}, []string{"xsel", "--clipboard", "--output"})
		} else {
			commands = append(commands, []string{"xclip", "-selection", "clipboard"}, []string{"xsel", "--clipboard", "--input"})
		}
	}
	return commands
}
