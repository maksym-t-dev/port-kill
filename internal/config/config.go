// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package config

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"time"
)

const maxConfigBytes = 1 << 20 // 1 MiB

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

// RefreshDuration returns the polling interval bounded to a safe minimum.
func (c Config) RefreshDuration() time.Duration {
	ms := c.RefreshIntervalMs
	if ms < 500 {
		ms = 500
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

	data, err := io.ReadAll(io.LimitReader(f, maxConfigBytes+1))
	if err != nil || len(data) > maxConfigBytes {
		return Default()
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default()
	}
	if cfg.RefreshIntervalMs < 500 {
		cfg.RefreshIntervalMs = 1500
	}
	if cfg.Theme == "" {
		cfg.Theme = "tokyo-night"
	}
	return cfg
}

// Save persists the configuration atomically to disk with restrictive permissions.
func Save(cfg Config) error {
	path, err := Path()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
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
