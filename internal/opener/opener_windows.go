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
	winDir, err := windows.GetSystemWindowsDirectory()
	if err != nil || strings.TrimSpace(winDir) == "" {
		winDir, err = windows.GetWindowsDirectory()
		if err != nil || strings.TrimSpace(winDir) == "" {
			return "", errors.New("unable to locate Windows directory for explorer.exe")
		}
	}
	clean := filepath.Clean(strings.TrimSpace(winDir))
	if !filepath.IsAbs(clean) || isUNCPath(clean) {
		return "", errors.New("invalid Windows directory for explorer.exe")
	}
	candidate := filepath.Join(clean, "explorer.exe")
	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", fmt.Errorf("explorer.exe not found in %s", clean)
	}
	return candidate, nil
}
