//go:build !windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package opener

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func openURLOS(validURL string) error {
	if runtime.GOOS == "darwin" {
		return launchDetached("/usr/bin/open", "--", validURL)
	}
	bin, err := resolveXdgOpen()
	if err != nil {
		return err
	}
	return launchDetached(bin, validURL)
}

func openFolderOS(cleanDir string) error {
	if runtime.GOOS == "darwin" {
		return launchDetached("/usr/bin/open", "-a", "Finder", "--", cleanDir)
	}
	bin, err := resolveXdgOpen()
	if err != nil {
		return err
	}
	return launchDetached(bin, cleanDir)
}

func resolveXdgOpen() (string, error) {
	const systemXdgOpen = "/usr/bin/xdg-open"
	if info, err := os.Stat(systemXdgOpen); err == nil && !info.IsDir() {
		return systemXdgOpen, nil
	}
	found, err := exec.LookPath("xdg-open")
	if err != nil {
		return "", fmt.Errorf("failed to locate xdg-open: %w", err)
	}
	clean := filepath.Clean(found)
	if !filepath.IsAbs(clean) || isUNCPath(clean) || hasControlChars(clean) {
		return "", fmt.Errorf("invalid xdg-open path: %q", found)
	}
	return clean, nil
}

func launchDetached(bin string, args ...string) error {
	cmd := exec.Command(bin, args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to launch %s: %w", bin, err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}
