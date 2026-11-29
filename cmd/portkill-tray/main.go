//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"portkill/internal/bridge"
	"portkill/internal/config"
	"portkill/internal/desktop"
	"portkill/internal/ports"
	"portkill/internal/process"
	"portkill/internal/tray"

	"golang.org/x/sys/windows"
)

func main() {
	lock, acquired, err := desktop.AcquireSingleInstance()
	if err != nil {
		log.Fatalf("acquire single-instance lock: %v", err)
	}
	if !acquired {
		return
	}
	defer lock.Release()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	desktop.EnablePerMonitorDPIAwareness()

	cfg := config.Load()
	scanner := ports.NewScanner()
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

	if err := popover.ApplyHotkey(cfg.Hotkey); err != nil {
		log.Printf("warning: failed to register hotkey %q: %v", cfg.Hotkey, err)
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
	tr.Start()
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

	var cmd *exec.Cmd
	if wtPath, err := exec.LookPath("wt.exe"); err == nil {
		cmd = exec.Command(wtPath, "--title", "PortKill", portkillExe)
	} else if pwshPath, err := exec.LookPath("pwsh.exe"); err == nil {
		escaped := strings.ReplaceAll(portkillExe, "'", "''")
		cmd = exec.Command(pwshPath, "-NoLogo", "-Command", "& '"+escaped+"'")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	} else {
		cmdPath, err := exec.LookPath("cmd.exe")
		if err != nil {
			cmdPath = "cmd.exe"
		}
		cmd = exec.Command(cmdPath, "/c", portkillExe)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE}
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launch terminal TUI: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func resolvePortKillExecutable() (string, error) {
	if selfPath, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(selfPath), "portkill.exe")
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	for _, name := range []string{"portkill.exe", "portkill"} {
		if found, err := exec.LookPath(name); err == nil {
			return found, nil
		}
	}
	return "", fmt.Errorf("could not locate portkill.exe next to executable or in PATH")
}
