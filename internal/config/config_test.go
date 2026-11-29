package config

import (
	"os"
	"path/filepath"
	"reflect"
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
