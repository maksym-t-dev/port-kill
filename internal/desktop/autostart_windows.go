//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/windows/registry"
)

const (
	autostartRunKeyPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	autostartValueName  = "PortKillTray"
	autostartExeName    = "portkill-tray.exe"
)

// IsAutostartEnabled reports whether PortKillTray is configured in HKCU Run
// and points to a valid existing PortKill tray executable.
func IsAutostartEnabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKeyPath, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()

	val, _, err := k.GetStringValue(autostartValueName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	selfPath, _ := os.Executable()
	return isValidAutostartCommand(val, selfPath), nil
}

// SetAutostartEnabled enables or disables launching the current executable at Windows sign-in.
func SetAutostartEnabled(enabled bool) error {
	if !enabled {
		k, err := registry.OpenKey(registry.CURRENT_USER, autostartRunKeyPath, registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer k.Close()

		err = k.DeleteValue(autostartValueName)
		if errors.Is(err, registry.ErrNotExist) {
			return nil
		}
		return err
	}

	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	cmdValue, err := formatAutostartCommand(exePath)
	if err != nil {
		return fmt.Errorf("format autostart command: %w", err)
	}

	k, _, err := registry.CreateKey(registry.CURRENT_USER, autostartRunKeyPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	return k.SetStringValue(autostartValueName, cmdValue)
}

func formatAutostartCommand(exePath string) (string, error) {
	if err := validateAutostartPath(exePath); err != nil {
		return "", err
	}
	resolved := exePath
	if sym, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = sym
	}
	if abs, err := filepath.Abs(resolved); err == nil {
		resolved = abs
	}
	resolved = filepath.Clean(resolved)
	if err := validateAutostartPath(resolved); err != nil {
		return "", err
	}
	return `"` + resolved + `"`, nil
}

func validateAutostartPath(p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("executable path cannot be empty")
	}
	if !utf8.ValidString(p) {
		return errors.New("executable path contains invalid UTF-8")
	}
	if strings.HasSuffix(p, `\`) {
		return errors.New("executable path cannot end with a backslash")
	}
	for _, r := range p {
		if r == '"' || r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return errors.New("executable path contains invalid characters")
		}
	}
	return nil
}

func parseAutostartExecutable(command string) (string, bool) {
	trimmed := strings.TrimSpace(command)
	if trimmed == "" {
		return "", false
	}
	for _, r := range trimmed {
		if (r < 0x20 && r != '\t') || r == 0x7f {
			return "", false
		}
	}

	var exe string
	if strings.HasPrefix(trimmed, `"`) {
		rest := trimmed[1:]
		end := strings.IndexByte(rest, '"')
		if end <= 0 {
			return "", false
		}
		exe = rest[:end]
		trailing := rest[end+1:]
		if trailing != "" && trailing[0] != ' ' && trailing[0] != '\t' {
			return "", false
		}
	} else {
		idx := strings.IndexAny(trimmed, " \t")
		if idx >= 0 {
			exe = trimmed[:idx]
		} else {
			exe = trimmed
		}
	}

	if validateAutostartPath(exe) != nil {
		return "", false
	}
	return exe, true
}

func isValidAutostartCommand(raw, selfPath string) bool {
	exePath, ok := parseAutostartExecutable(raw)
	if !ok {
		return false
	}
	info, err := os.Stat(exePath)
	if err != nil || info.IsDir() {
		return false
	}
	if selfPath != "" && sameExecutablePath(exePath, selfPath) {
		return true
	}
	return strings.EqualFold(filepath.Base(exePath), autostartExeName)
}
