// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxConfigBytes = 1 << 20 // 1 MiB

	// MinRefreshIntervalMs is the minimum allowed polling interval in milliseconds.
	MinRefreshIntervalMs = 500
	// MaxRefreshIntervalMs is the maximum allowed polling interval in milliseconds.
	MaxRefreshIntervalMs = 60_000
	// MaxHotkeyLen is the maximum allowed hotkey string length in bytes.
	MaxHotkeyLen = 128
	// MaxFavoritePorts is the maximum number of favorite ports stored in config.
	MaxFavoritePorts = 256
)

// Config stores user preferences for PortKill.
type Config struct {
	RefreshIntervalMs int      `json:"refresh_interval_ms"`
	DefaultListenOnly bool     `json:"default_listen_only"`
	Theme             string   `json:"theme"`
	FavoritePorts     []uint32 `json:"favorite_ports"`
	ConfirmOnSystem   bool     `json:"confirm_on_system"`
	ConfirmOnBatch    bool     `json:"confirm_on_batch"`
	Hotkey            string   `json:"hotkey"`
	ShowAdvancedTab   bool     `json:"show_advanced_tab"`
}

// Default returns sensible out-of-the-box configuration.
func Default() Config {
	return Config{
		RefreshIntervalMs: 1500,
		DefaultListenOnly: true,
		Theme:             "tokyo-night",
		FavoritePorts:     []uint32{3000, 3001, 4200, 5173, 8000, 8080, 5432, 6379},
		ConfirmOnSystem:   true,
		ConfirmOnBatch:    true,
		Hotkey:            "Ctrl+Alt+Shift+P",
		ShowAdvancedTab:   true,
	}
}

// RefreshDuration returns the polling interval bounded to [MinRefreshIntervalMs, MaxRefreshIntervalMs].
func (c Config) RefreshDuration() time.Duration {
	ms := c.RefreshIntervalMs
	if ms < MinRefreshIntervalMs {
		ms = MinRefreshIntervalMs
	} else if ms > MaxRefreshIntervalMs {
		ms = MaxRefreshIntervalMs
	}
	return time.Duration(ms) * time.Millisecond
}

// IsFavorite reports whether port is marked as a favorite dev port.
func (c Config) IsFavorite(port uint32) bool {
	for _, p := range c.FavoritePorts {
		if p == port {
			return true
		}
	}
	return false
}

// Path returns the OS-specific config file location.
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "portkill", "config.json"), nil
}

// Load reads configuration from disk, falling back to Default on missing, oversized, or invalid files.
func Load() Config {
	cfg := Default()
	path, err := Path()
	if err != nil {
		return cfg
	}

	f, err := os.Open(path)
	if err != nil {
		return cfg
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return Default()
	}

	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil || len(data) > maxConfigBytes {
		return Default()
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default()
	}
	if cfg.RefreshIntervalMs < MinRefreshIntervalMs {
		cfg.RefreshIntervalMs = 1500
	} else if cfg.RefreshIntervalMs > MaxRefreshIntervalMs {
		cfg.RefreshIntervalMs = MaxRefreshIntervalMs
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Theme)) {
	case "tokyo-night", "catppuccin", "nord":
		cfg.Theme = strings.ToLower(strings.TrimSpace(cfg.Theme))
	default:
		cfg.Theme = "tokyo-night"
	}
	cfg.Hotkey = strings.TrimSpace(cfg.Hotkey)
	if !isValidHotkeyString(cfg.Hotkey) {
		cfg.Hotkey = Default().Hotkey
	}
	cfg.FavoritePorts = normalizeFavoritePorts(cfg.FavoritePorts)
	return cfg
}

func isValidHotkeyString(s string) bool {
	if len(s) > MaxHotkeyLen || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return false
		}
	}
	return true
}

func normalizeFavoritePorts(ports []uint32) []uint32 {
	if ports == nil {
		return nil
	}
	capLen := len(ports)
	if capLen > MaxFavoritePorts {
		capLen = MaxFavoritePorts
	}
	seen := make(map[uint32]struct{}, capLen)
	out := make([]uint32, 0, capLen)
	for _, p := range ports {
		if p < 1 || p > 65535 {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
		if len(out) >= MaxFavoritePorts {
			break
		}
	}
	return out
}

// Save persists the configuration atomically to disk with restrictive permissions.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("config directory is not a regular directory")
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&^0o700 != 0 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("config file path must not be a symlink")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > maxConfigBytes {
		return errors.New("config exceeds maximum allowed size")
	}

	tmpFile, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	if err := tmpFile.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmpFile.Write(data); err != nil {
		return err
	}
	if err := tmpFile.Sync(); err != nil {
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
