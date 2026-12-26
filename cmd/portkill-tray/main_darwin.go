//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/maksym-t-dev/port-kill/internal/bridge"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/desktop"
	"github.com/maksym-t-dev/port-kill/internal/docker"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/tray"
)

const defaultHotkey = "Ctrl+Alt+Shift+P"

func main() {
	lock, acquired, err := desktop.AcquireSingleInstance()
	if err != nil {
		log.Fatalf("acquire single-instance lock: %v", err)
	}
	if !acquired {
		desktop.NotifyExistingInstance()
		return
	}
	defer lock.Release()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cfg := config.Load()
	scanner := ports.NewScannerWithEnricher(docker.NewClient())
	killer := process.NewKiller()

	var popover *desktop.Popover

	b := bridge.New(scanner, killer, cfg, bridge.HostHooks{
		GetAutostart: desktop.IsAutostartEnabled,
		SetAutostart: func(enabled bool) error {
			if err := desktop.SetAutostartEnabled(enabled); err != nil {
				return err
			}
			if popover != nil {
				popover.SetAutostartChecked(enabled)
			}
			return nil
		},
		ApplyHotkey: func(hotkey string) error {
			if popover == nil {
				return nil
			}
			return popover.ApplyHotkey(hotkey)
		},
		OpenTUI: openTerminalTUI,
		HideWindow: func() {
			if popover != nil {
				popover.Hide()
			}
		},
		SetPinned: func(pinned bool) {
			if popover != nil {
				popover.SetPinned(pinned)
			}
		},
		SetCollapsed: func(collapsed bool) {
			if popover != nil {
				popover.SetCollapsed(collapsed)
			}
		},
		StartDrag: func() {
			if popover != nil {
				popover.StartDrag()
			}
		},
		OnDevCountChanged: func(devCount int) {
			if popover != nil {
				popover.UpdateDevCount(devCount)
			}
		},
	})

	popover, err = desktop.NewPopover(b, tray.GeneratePNG(), desktop.PopoverCallbacks{
		OnOpenTUI: func() {
			if err := openTerminalTUI(); err != nil {
				log.Printf("open terminal TUI: %v", err)
			}
		},
		IsAutostart:  desktop.IsAutostartEnabled,
		OnToggleAuto: desktop.SetAutostartEnabled,
		OnQuit: func() {
			if popover != nil {
				popover.Quit()
			}
		},
	})
	if err != nil {
		log.Fatalf("initialize macOS desktop popover: %v", err)
	}
	defer popover.Destroy()

	if err := lock.ListenForShowRequests(func() {
		popover.Show()
	}); err != nil {
		log.Printf("warning: failed to start single-instance listener: %v", err)
	}

	if err := popover.ApplyHotkey(cfg.Hotkey); err != nil {
		log.Printf("warning: failed to register hotkey %q (default is %q): %v", cfg.Hotkey, defaultHotkey, err)
	}

	// Seed the menu bar tooltip with the current active dev port count.
	go func() {
		_, _ = b.ListPorts("dev")
	}()

	popover.Run()
}

func openTerminalTUI() error {
	portkillBin, err := resolvePortKillExecutable()
	if err != nil {
		return err
	}
	cmd, err := buildTerminalTUICommand(portkillBin)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch Terminal.app: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func buildTerminalTUICommand(portkillBin string) (*exec.Cmd, error) {
	if err := validatePortKillBin(portkillBin); err != nil {
		return nil, err
	}
	return exec.Command(
		"/usr/bin/osascript",
		"-e", `on run argv`,
		"-e", `tell application "Terminal"`,
		"-e", `activate`,
		"-e", `do script (quoted form of item 1 of argv)`,
		"-e", `end tell`,
		"-e", `end run`,
		"--", portkillBin,
	), nil
}

func validatePortKillBin(p string) error {
	if p == "" || strings.TrimSpace(p) == "" {
		return fmt.Errorf("executable path is empty")
	}
	if !utf8.ValidString(p) {
		return fmt.Errorf("executable path contains invalid UTF-8")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) ||
			(r >= 0x202A && r <= 0x202E) ||
			(r >= 0x2066 && r <= 0x2069) ||
			r == 0x200E || r == 0x200F || r == 0x061C {
			return fmt.Errorf("executable path contains invalid control characters")
		}
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("executable path must be absolute")
	}
	return nil
}

func resolvePortKillExecutable() (string, error) {
	if selfPath, err := os.Executable(); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(selfPath); symErr == nil {
			if err := validatePortKillBin(resolved); err != nil {
				return "", fmt.Errorf("invalid resolved executable path: %w", err)
			}
			selfPath = resolved
		}
		candidate := filepath.Join(filepath.Dir(selfPath), "portkill")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			if resolved, symErr := filepath.EvalSymlinks(candidate); symErr == nil {
				candidate = resolved
			}
			if err := validatePortKillBin(candidate); err != nil {
				return "", fmt.Errorf("invalid portkill executable path: %w", err)
			}
			return candidate, nil
		}
	}
	if found, err := exec.LookPath("portkill"); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(found); symErr == nil {
			found = resolved
		}
		if err := validatePortKillBin(found); err != nil {
			return "", fmt.Errorf("invalid portkill executable path: %w", err)
		}
		return found, nil
	}
	return "", fmt.Errorf("could not locate portkill next to executable or in PATH")
}
