//go:build !windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package opener

import (
	"fmt"
	"os/exec"
	"runtime"
)

func openURLOS(validURL string) error {
	if runtime.GOOS == "darwin" {
		return launchDetached("open", "--", validURL)
	}
	return launchDetached("xdg-open", validURL)
}

func openFolderOS(cleanDir string) error {
	if runtime.GOOS == "darwin" {
		return launchDetached("open", "-a", "Finder", "--", cleanDir)
	}
	return launchDetached("xdg-open", cleanDir)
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
