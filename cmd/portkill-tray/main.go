//go:build windows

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
	"unsafe"

	"github.com/maksym-t-dev/port-kill/internal/bridge"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/desktop"
	"github.com/maksym-t-dev/port-kill/internal/docker"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/tray"

	"golang.org/x/sys/windows"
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

	desktop.EnablePerMonitorDPIAwareness()

	cfg := config.Load()
	scanner := ports.NewScannerWithEnricher(docker.NewClient())
	killer := process.NewKiller()

	var popover *desktop.Popover
	var tr *tray.Tray

	b := bridge.New(scanner, killer, cfg, bridge.HostHooks{
		GetAutostart: desktop.IsAutostartEnabled,
		SetAutostart: func(enabled bool) error {
			if err := desktop.SetAutostartEnabled(enabled); err != nil {
				return err
			}
			if tr != nil {
				tr.SetAutostartChecked(enabled)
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
			if tr != nil {
				tr.UpdateDevCount(devCount)
			}
		},
	})

	popover, err = desktop.NewPopover(b)
	if err != nil {
		log.Fatalf("initialize desktop popover: %v", err)
	}
	defer popover.Destroy()

	if err := popover.ApplyHotkey(cfg.Hotkey); err != nil {
		log.Printf("warning: failed to register hotkey %q (default is %q): %v", cfg.Hotkey, defaultHotkey, err)
	}

	tr = tray.New(tray.Callbacks{
		OnOpen: func() {
			popover.ToggleFromTray()
		},
		OnOpenTUI: func() {
			if err := openTerminalTUI(); err != nil {
				log.Printf("open terminal TUI: %v", err)
			}
		},
		IsAutostart:  desktop.IsAutostartEnabled,
		OnToggleAuto: desktop.SetAutostartEnabled,
		OnQuit: func() {
			popover.Quit()
		},
	})
	if err := tr.Start(); err != nil {
		log.Printf("warning: failed to start system tray: %v", err)
	}
	defer tr.Quit()

	// Seed the tray tooltip with the current active dev port count.
	go func() {
		_, _ = b.ListPorts("dev")
	}()

	popover.Run()
}

func openTerminalTUI() error {
	portkillExe, err := resolvePortKillExecutable()
	if err != nil {
		return err
	}
	if err := validateLauncherExecutable(portkillExe); err != nil {
		return fmt.Errorf("invalid portkill executable path: %w", err)
	}

	// Prefer Windows Terminal when available and the path does not contain ';',
	// which wt.exe interprets as a subcommand separator.
	if !strings.Contains(portkillExe, ";") {
		if wtPath, ok := resolveWindowsTerminalExecutable(); ok {
			cmd := exec.Command(wtPath, "--title", "PortKill", "--", portkillExe)
			if startErr := cmd.Start(); startErr == nil {
				go func() {
					_ = cmd.Wait()
				}()
				return nil
			}
		}
	}

	// Fall back to direct CreateProcess with CREATE_NEW_CONSOLE (no cmd.exe shell),
	// safely handling spaces, '&', and special characters in portkillExe while
	// attaching the new console directly to stdin/stdout/stderr.
	return launchInNewConsole(portkillExe)
}

func validateLauncherExecutable(p string) error {
	if p == "" || strings.TrimSpace(p) == "" {
		return fmt.Errorf("executable path is empty")
	}
	if !utf8.ValidString(p) {
		return fmt.Errorf("executable path contains invalid UTF-8")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return fmt.Errorf("executable path contains invalid control characters")
		}
	}
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		return fmt.Errorf("UNC executable paths are not allowed")
	}
	if !filepath.IsAbs(p) {
		return fmt.Errorf("executable path must be absolute")
	}
	return nil
}

func resolveWindowsTerminalExecutable() (string, bool) {
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		cleanLocal := filepath.Clean(localAppData)
		if validateLauncherExecutable(cleanLocal) == nil {
			candidate := filepath.Join(cleanLocal, "Microsoft", "WindowsApps", "wt.exe")
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				if resolved, symErr := filepath.EvalSymlinks(candidate); symErr == nil {
					candidate = resolved
				}
				if validateLauncherExecutable(candidate) == nil {
					return candidate, true
				}
			}
		}
	}
	if wtPath, err := exec.LookPath("wt.exe"); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(wtPath); symErr == nil {
			wtPath = resolved
		}
		if validateLauncherExecutable(wtPath) == nil {
			return wtPath, true
		}
	}
	return "", false
}

func launchInNewConsole(portkillExe string) error {
	appName, err := windows.UTF16PtrFromString(portkillExe)
	if err != nil {
		return fmt.Errorf("encode executable path: %w", err)
	}
	cmdLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{portkillExe}))
	if err != nil {
		return fmt.Errorf("encode command line: %w", err)
	}
	workDir, err := windows.UTF16PtrFromString(filepath.Dir(portkillExe))
	if err != nil {
		return fmt.Errorf("encode working directory: %w", err)
	}
	title, err := windows.UTF16PtrFromString("PortKill")
	if err != nil {
		return fmt.Errorf("encode console title: %w", err)
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Title = title

	var pi windows.ProcessInformation
	if err := windows.CreateProcess(
		appName,
		cmdLine,
		nil,
		nil,
		false,
		windows.CREATE_NEW_CONSOLE,
		nil,
		workDir,
		&si,
		&pi,
	); err != nil {
		return fmt.Errorf("launch terminal TUI: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)
	_ = windows.CloseHandle(pi.Process)
	return nil
}

func resolvePortKillExecutable() (string, error) {
	if selfPath, err := os.Executable(); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(selfPath); symErr == nil {
			if err := validateLauncherExecutable(resolved); err != nil {
				return "", fmt.Errorf("invalid resolved executable path: %w", err)
			}
			selfPath = resolved
		}
		candidate := filepath.Join(filepath.Dir(selfPath), "portkill.exe")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			if resolved, symErr := filepath.EvalSymlinks(candidate); symErr == nil {
				candidate = resolved
			}
			if err := validateLauncherExecutable(candidate); err != nil {
				return "", fmt.Errorf("invalid portkill executable path: %w", err)
			}
			return candidate, nil
		}
	}
	if found, err := exec.LookPath("portkill.exe"); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(found); symErr == nil {
			found = resolved
		}
		if err := validateLauncherExecutable(found); err != nil {
			return "", fmt.Errorf("invalid portkill executable path: %w", err)
		}
		return found, nil
	}
	return "", fmt.Errorf("could not locate portkill.exe next to executable or in PATH")
}
