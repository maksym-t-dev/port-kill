//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const (
	launchAgentLabel         = "com.portkill.tray"
	launchAgentFile          = "com.portkill.tray.plist"
	autostartExeName         = "portkill-tray"
	maxLaunchAgentPlistBytes = 64 << 10 // 64 KiB
)

func launchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return filepath.Join(home, "Library", "LaunchAgents", launchAgentFile), nil
}

// IsAutostartEnabled reports whether the PortKill LaunchAgent plist exists and
// points to an existing PortKill tray executable.
func IsAutostartEnabled() (bool, error) {
	plistPath, err := launchAgentPath()
	if err != nil {
		return false, err
	}
	f, err := os.Open(plistPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}

	data, err := io.ReadAll(io.LimitReader(f, maxLaunchAgentPlistBytes+1))
	if err != nil {
		return false, err
	}
	if len(data) > maxLaunchAgentPlistBytes {
		return false, nil
	}
	selfPath, _ := os.Executable()
	return isValidLaunchAgentPlist(data, selfPath), nil
}

// SetAutostartEnabled creates or removes the macOS LaunchAgent plist for
// launching PortKill automatically at login.
func SetAutostartEnabled(enabled bool) error {
	plistPath, err := launchAgentPath()
	if err != nil {
		return err
	}

	if !enabled {
		err := os.Remove(plistPath)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	exePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("resolve executable path: %w", err)
	}
	resolved, err := resolveAutostartPath(exePath)
	if err != nil {
		return fmt.Errorf("validate executable path: %w", err)
	}

	plistBytes, err := buildLaunchAgentPlist(resolved)
	if err != nil {
		return err
	}

	dir := filepath.Dir(plistPath)
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("LaunchAgents path is not a regular directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("stat LaunchAgents directory: %w", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create LaunchAgents directory: %w", err)
	}

	tmp, err := os.CreateTemp(dir, ".com.portkill.tray-*.plist.tmp")
	if err != nil {
		return fmt.Errorf("create temporary plist: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(plistBytes); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, plistPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func resolveAutostartPath(exePath string) (string, error) {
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
	return resolved, nil
}

func validateAutostartPath(p string) error {
	if strings.TrimSpace(p) == "" {
		return errors.New("executable path cannot be empty")
	}
	if !utf8.ValidString(p) {
		return errors.New("executable path contains invalid UTF-8")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return errors.New("executable path contains control characters")
		}
	}
	return nil
}

func buildLaunchAgentPlist(exePath string) ([]byte, error) {
	var escaped bytes.Buffer
	if err := xml.EscapeText(&escaped, []byte(exePath)); err != nil {
		return nil, fmt.Errorf("escape executable path for plist: %w", err)
	}

	content := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<false/>
</dict>
</plist>
`, launchAgentLabel, escaped.String())

	return []byte(content), nil
}

func parseLaunchAgentProgram(data []byte) (string, bool) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	inProgramArgs := false
	inArray := false
	lastKey := ""

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "key":
				var keyText string
				if err := dec.DecodeElement(&keyText, &t); err == nil {
					lastKey = strings.TrimSpace(keyText)
					inProgramArgs = lastKey == "ProgramArguments"
				}
			case "array":
				if inProgramArgs {
					inArray = true
				}
			case "string":
				if inProgramArgs && inArray {
					var val string
					if err := dec.DecodeElement(&val, &t); err == nil {
						val = strings.TrimSpace(val)
						if val != "" && validateAutostartPath(val) == nil {
							return val, true
						}
					}
					return "", false
				}
			}
		case xml.EndElement:
			if t.Name.Local == "array" && inArray {
				inArray = false
				inProgramArgs = false
			}
		}
	}
	return "", false
}

func isValidLaunchAgentPlist(data []byte, selfPath string) bool {
	exePath, ok := parseLaunchAgentProgram(data)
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

func sameExecutablePath(targetPath, selfPath string) bool {
	targetNorm := normalizeExecutablePath(targetPath)
	selfNorm := normalizeExecutablePath(selfPath)
	if targetNorm == "" || selfNorm == "" {
		return false
	}
	if infoTarget, err1 := os.Stat(targetNorm); err1 == nil && !infoTarget.IsDir() {
		if infoSelf, err2 := os.Stat(selfNorm); err2 == nil && !infoSelf.IsDir() {
			if os.SameFile(infoTarget, infoSelf) {
				return true
			}
		}
	}
	return targetNorm == selfNorm
}

func normalizeExecutablePath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(trimmed); err == nil {
		trimmed = resolved
	}
	if abs, err := filepath.Abs(trimmed); err == nil {
		trimmed = abs
	}
	return filepath.Clean(trimmed)
}
