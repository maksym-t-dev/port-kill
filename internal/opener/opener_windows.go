//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package opener

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32           = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

const swShowNormal = 1

func openURLOS(validURL string) error {
	verb, err := windows.UTF16PtrFromString("open")
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(validURL)
	if err != nil {
		return err
	}

	r1, _, callErr := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(target)),
		0,
		0,
		uintptr(swShowNormal),
	)
	if r1 <= 32 {
		if callErr != nil && callErr != windows.ERROR_SUCCESS {
			return fmt.Errorf("failed to open URL: %w (code %d)", callErr, r1)
		}
		return fmt.Errorf("failed to open URL (ShellExecuteW code %d)", r1)
	}
	return nil
}

func openFolderOS(cleanDir string) error {
	explorerPath, err := resolveExplorerPath()
	if err != nil {
		return fmt.Errorf("failed to open folder: %w", err)
	}
	cmd := exec.Command(explorerPath, cleanDir)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to open folder: %w", err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func resolveExplorerPath() (string, error) {
	var candidates []string
	if winDir, err := windows.GetWindowsDirectory(); err == nil {
		if trimmed := strings.TrimSpace(winDir); trimmed != "" {
			candidates = append(candidates, trimmed)
		}
	}
	if sysRoot := strings.TrimSpace(os.Getenv("SystemRoot")); sysRoot != "" {
		candidates = append(candidates, sysRoot)
	}

	for _, dir := range candidates {
		clean := filepath.Clean(dir)
		if !filepath.IsAbs(clean) {
			continue
		}
		candidate := filepath.Join(clean, "explorer.exe")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, nil
		}
	}
	for _, dir := range candidates {
		clean := filepath.Clean(dir)
		if filepath.IsAbs(clean) {
			return filepath.Join(clean, "explorer.exe"), nil
		}
	}
	return "", errors.New("unable to locate Windows directory for explorer.exe")
}
