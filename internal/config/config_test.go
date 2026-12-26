// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package config

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func setTempConfigDir(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("AppData", tmp)
	t.Setenv("XDG_CONFIG_HOME", tmp)
	t.Setenv("HOME", tmp)

	path, err := Path()
	if err != nil {
		t.Fatalf("Path() failed: %v", err)
	}
	if !strings.HasPrefix(filepath.Clean(path), filepath.Clean(tmp)) {
		t.Fatalf("expected config path %q to be inside temp dir %q", path, tmp)
	}
	return path
}

func TestDefaultConfig(t *testing.T) {
	cfg := Default()

	if cfg.RefreshIntervalMs != 1500 {
		t.Errorf("RefreshIntervalMs = %d, want 1500", cfg.RefreshIntervalMs)
	}
	if !cfg.DefaultListenOnly {
		t.Error("expected DefaultListenOnly to be true")
	}
	if cfg.Theme != "tokyo-night" {
		t.Errorf("Theme = %q, want %q", cfg.Theme, "tokyo-night")
	}
	if !cfg.ConfirmOnSystem {
		t.Error("expected ConfirmOnSystem to be true")
	}
	if !cfg.ConfirmOnBatch {
		t.Error("expected ConfirmOnBatch to be true")
	}
	if cfg.Hotkey != "Ctrl+Alt+Shift+P" {
		t.Errorf("Hotkey = %q, want %q", cfg.Hotkey, "Ctrl+Alt+Shift+P")
	}
	if !cfg.ShowAdvancedTab {
		t.Error("expected ShowAdvancedTab to be true")
	}
	if !cfg.IsFavorite(3000) {
		t.Error("expected port 3000 to be a default favorite")
	}
	if cfg.IsFavorite(65432) {
		t.Error("expected port 65432 not to be a default favorite")
	}
}

func TestRefreshDuration(t *testing.T) {
	if got := (Config{RefreshIntervalMs: 2500}).RefreshDuration(); got != 2500*time.Millisecond {
		t.Errorf("RefreshDuration(2500) = %v, want 2.5s", got)
	}
	if got := (Config{RefreshIntervalMs: 100}).RefreshDuration(); got != 500*time.Millisecond {
		t.Errorf("RefreshDuration(100) = %v, want 500ms", got)
	}
	if got := (Config{RefreshIntervalMs: 0}).RefreshDuration(); got != 500*time.Millisecond {
		t.Errorf("RefreshDuration(0) = %v, want 500ms", got)
	}
}

func TestLoadMissingReturnsDefault(t *testing.T) {
	setTempConfigDir(t)

	got := Load()
	want := Default()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() on missing file = %+v, want %+v", got, want)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	path := setTempConfigDir(t)

	want := Config{
		RefreshIntervalMs: 2000,
		DefaultListenOnly: false,
		Theme:             "catppuccin",
		FavoritePorts:     []uint32{3000, 8080, 9090},
		ConfirmOnSystem:   false,
		ConfirmOnBatch:    true,
		Hotkey:            "Ctrl+Alt+K",
		ShowAdvancedTab:   false,
	}

	if err := Save(want); err != nil {
		t.Fatalf("Save() failed: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected saved config file at %q: %v", path, err)
	}

	got := Load()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() = %+v, want %+v", got, want)
	}
}

func TestLoadInvalidJSONFallsBackToDefault(t *testing.T) {
	path := setTempConfigDir(t)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"refresh_interval_ms": [invalid json`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := Load()
	want := Default()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() on invalid JSON = %+v, want %+v", got, want)
	}
}

func TestLoadNormalizesInvalidValues(t *testing.T) {
	path := setTempConfigDir(t)

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"refresh_interval_ms": 100, "theme": ""}`), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	got := Load()
	if got.RefreshIntervalMs != 1500 {
		t.Errorf("RefreshIntervalMs = %d, want 1500", got.RefreshIntervalMs)
	}
	if got.Theme != "tokyo-night" {
		t.Errorf("Theme = %q, want %q", got.Theme, "tokyo-night")
	}
	if got.Hotkey != "Ctrl+Alt+Shift+P" {
		t.Errorf("Hotkey = %q, want %q", got.Hotkey, "Ctrl+Alt+Shift+P")
	}
}

func TestSaveAtomicOverwriteAndPermissions(t *testing.T) {
	path := setTempConfigDir(t)

	first := Default()
	first.Theme = "tokyo-night"
	if err := Save(first); err != nil {
		t.Fatalf("first Save() failed: %v", err)
	}

	second := Default()
	second.Theme = "nord"
	second.RefreshIntervalMs = 3000
	second.FavoritePorts = []uint32{8080, 9090}
	if err := Save(second); err != nil {
		t.Fatalf("second Save() failed: %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", path, err)
	}
	var parsed Config
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("saved config is not valid JSON: %v", err)
	}
	if !reflect.DeepEqual(parsed, second) {
		t.Fatalf("saved JSON = %+v, want %+v", parsed, second)
	}
	if loaded := Load(); !reflect.DeepEqual(loaded, second) {
		t.Fatalf("Load() after overwrite = %+v, want %+v", loaded, second)
	}

	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".config-") {
			t.Fatalf("unexpected leftover temp file: %s", entry.Name())
		}
	}

	if runtime.GOOS != "windows" {
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatalf("Stat dir: %v", err)
		}
		if got := dirInfo.Mode().Perm(); got != 0o700 {
			t.Fatalf("config dir perms = %o, want 700", got)
		}

		fileInfo, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat file: %v", err)
		}
		if got := fileInfo.Mode().Perm(); got != 0o600 {
			t.Fatalf("config file perms = %o, want 600", got)
		}
	}
}

func TestLoadOversizedConfigFallsBackToDefault(t *testing.T) {
	path := setTempConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	prefix := []byte(`{"theme":"catppuccin","refresh_interval_ms":2000}`)
	exactLimit := make([]byte, maxConfigBytes)
	copy(exactLimit, prefix)
	for i := len(prefix); i < len(exactLimit); i++ {
		exactLimit[i] = ' '
	}
	if err := os.WriteFile(path, exactLimit, 0o600); err != nil {
		t.Fatalf("WriteFile exact limit: %v", err)
	}
	gotAtLimit := Load()
	if gotAtLimit.Theme != "catppuccin" || gotAtLimit.RefreshIntervalMs != 2000 {
		t.Fatalf("expected 1 MiB config to load, got %+v", gotAtLimit)
	}

	oversized := append(bytes.Clone(exactLimit), ' ')
	if len(oversized) != maxConfigBytes+1 {
		t.Fatalf("unexpected oversized length %d", len(oversized))
	}
	if err := os.WriteFile(path, oversized, 0o600); err != nil {
		t.Fatalf("WriteFile oversized: %v", err)
	}

	gotOversized := Load()
	want := Default()
	if !reflect.DeepEqual(gotOversized, want) {
		t.Fatalf("Load() on >1 MiB config = %+v, want %+v", gotOversized, want)
	}
}

func TestRefreshDurationClampsOverflow(t *testing.T) {
	if got := (Config{RefreshIntervalMs: math.MaxInt}).RefreshDuration(); got != MaxRefreshIntervalMs*time.Millisecond {
		t.Errorf("RefreshDuration(math.MaxInt) = %v, want %v", got, MaxRefreshIntervalMs*time.Millisecond)
	}
	if got := (Config{RefreshIntervalMs: -1}).RefreshDuration(); got != MinRefreshIntervalMs*time.Millisecond {
		t.Errorf("RefreshDuration(-1) = %v, want %v", got, MinRefreshIntervalMs*time.Millisecond)
	}
	if got := (Config{RefreshIntervalMs: 0}).RefreshDuration(); got != MinRefreshIntervalMs*time.Millisecond {
		t.Errorf("RefreshDuration(0) = %v, want %v", got, MinRefreshIntervalMs*time.Millisecond)
	}
}

func TestLoadClampsThemeFavoritesAndHotkey(t *testing.T) {
	path := setTempConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	favs := make([]uint32, 0, MaxFavoritePorts+10)
	favs = append(favs, 0, 70000, 3000, 3000)
	for p := uint32(4000); p < uint32(4000+MaxFavoritePorts+5); p++ {
		favs = append(favs, p)
	}

	t.Run("unknown theme, invalid/duplicate/excess favorites, oversized hotkey", func(t *testing.T) {
		raw, err := json.Marshal(map[string]any{
			"refresh_interval_ms": MaxRefreshIntervalMs + 5000,
			"theme":               "dracula",
			"favorite_ports":      favs,
			"hotkey":              strings.Repeat("K", MaxHotkeyLen+1),
		})
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		got := Load()
		if got.RefreshIntervalMs != MaxRefreshIntervalMs {
			t.Errorf("RefreshIntervalMs = %d, want %d", got.RefreshIntervalMs, MaxRefreshIntervalMs)
		}
		if got.Theme != "tokyo-night" {
			t.Errorf("Theme = %q, want tokyo-night", got.Theme)
		}
		if got.Hotkey != Default().Hotkey {
			t.Errorf("Hotkey = %q, want default %q", got.Hotkey, Default().Hotkey)
		}
		if len(got.FavoritePorts) != MaxFavoritePorts {
			t.Fatalf("len(FavoritePorts) = %d, want %d", len(got.FavoritePorts), MaxFavoritePorts)
		}
		if got.FavoritePorts[0] != 3000 {
			t.Errorf("FavoritePorts[0] = %d, want 3000", got.FavoritePorts[0])
		}
		for _, p := range got.FavoritePorts {
			if p < 1 || p > 65535 {
				t.Errorf("invalid favorite port survived normalization: %d", p)
			}
		}
	})

	t.Run("control char hotkey falls back to default", func(t *testing.T) {
		raw, err := json.Marshal(map[string]any{
			"hotkey": "Ctrl+Alt+\x1bP",
		})
		if err != nil {
			t.Fatalf("json.Marshal: %v", err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
		got := Load()
		if got.Hotkey != Default().Hotkey {
			t.Errorf("Hotkey = %q, want default %q", got.Hotkey, Default().Hotkey)
		}
	})
}

func TestSaveRejectsSymlinkedConfigFile(t *testing.T) {
	path := setTempConfigDir(t)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	target := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(target, []byte(`{"sentinel":true}`), 0o600); err != nil {
		t.Fatalf("WriteFile target: %v", err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable in this environment: %v", err)
	}

	if err := Save(Default()); err == nil {
		t.Fatal("expected Save() to reject symlinked config.json")
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile target: %v", err)
	}
	if string(data) != `{"sentinel":true}` {
		t.Fatalf("symlink target was modified: %s", string(data))
	}
}
