//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseHotkeyDarwin(t *testing.T) {
	t.Run("default hotkey", func(t *testing.T) {
		spec, enabled, err := ParseHotkey(DefaultHotkey)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !enabled {
			t.Fatal("expected enabled=true")
		}
		wantMods := carbonControlKey | carbonOptionKey | carbonShiftKey
		if spec.Modifiers != wantMods {
			t.Fatalf("modifiers = 0x%x, want 0x%x", spec.Modifiers, wantMods)
		}
		if spec.KeyCode != 0x23 {
			t.Fatalf("keycode = 0x%x, want 0x23 (P)", spec.KeyCode)
		}
		if spec.Normalized != "Ctrl+Alt+Shift+P" {
			t.Fatalf("normalized = %q, want %q", spec.Normalized, "Ctrl+Alt+Shift+P")
		}
	})

	t.Run("macOS Cmd and Option aliases", func(t *testing.T) {
		spec, enabled, err := ParseHotkey("cmd+option+k")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !enabled {
			t.Fatal("expected enabled=true")
		}
		wantMods := carbonCmdKey | carbonOptionKey
		if spec.Modifiers != wantMods {
			t.Fatalf("modifiers = 0x%x, want 0x%x", spec.Modifiers, wantMods)
		}
		if spec.Normalized != "Alt+Cmd+K" {
			t.Fatalf("normalized = %q, want %q", spec.Normalized, "Alt+Cmd+K")
		}
	})

	t.Run("disabled forms", func(t *testing.T) {
		for _, raw := range []string{"", " ", "none", "NONE", "off", "disabled"} {
			_, enabled, err := ParseHotkey(raw)
			if err != nil {
				t.Fatalf("ParseHotkey(%q) error = %v", raw, err)
			}
			if enabled {
				t.Fatalf("ParseHotkey(%q) enabled = true, want false", raw)
			}
		}
	})

	t.Run("invalid forms", func(t *testing.T) {
		for _, raw := range []string{"P", "Ctrl+Shift", "Ctrl+Ctrl+P", "Ctrl+Alt+UnknownKey", "Ctrl++P"} {
			if _, _, err := ParseHotkey(raw); err == nil {
				t.Fatalf("ParseHotkey(%q) expected error, got nil", raw)
			}
		}
	})
}

func TestLaunchAgentPlistRoundTrip(t *testing.T) {
	tmpDir := t.TempDir()
	exePath := filepath.Join(tmpDir, "My & Apps", "portkill-tray")
	if err := os.MkdirAll(filepath.Dir(exePath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(exePath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake executable: %v", err)
	}

	plist, err := buildLaunchAgentPlist(exePath)
	if err != nil {
		t.Fatalf("buildLaunchAgentPlist: %v", err)
	}

	parsed, ok := parseLaunchAgentProgram(plist)
	if !ok {
		t.Fatal("parseLaunchAgentProgram returned ok=false")
	}
	if parsed != exePath {
		t.Fatalf("parsed program = %q, want %q", parsed, exePath)
	}
	if !isValidLaunchAgentPlist(plist, exePath) {
		t.Fatal("isValidLaunchAgentPlist returned false for valid plist")
	}
	if isValidLaunchAgentPlist([]byte("<plist></plist>"), exePath) {
		t.Fatal("isValidLaunchAgentPlist returned true for empty plist")
	}
}

func TestSingleInstanceDarwin(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)

	lock1, acquired1, err := AcquireSingleInstance()
	if err != nil {
		t.Fatalf("AcquireSingleInstance #1 error: %v", err)
	}
	if !acquired1 || lock1 == nil {
		t.Fatal("expected first AcquireSingleInstance to succeed")
	}
	defer lock1.Release()

	lock2, acquired2, err := AcquireSingleInstance()
	if err != nil {
		t.Fatalf("AcquireSingleInstance #2 error: %v", err)
	}
	if acquired2 || lock2 != nil {
		t.Fatal("expected second AcquireSingleInstance to fail while lock1 is held")
	}

	shown := make(chan struct{}, 1)
	if err := lock1.ListenForShowRequests(func() {
		select {
		case shown <- struct{}{}:
		default:
		}
	}); err != nil {
		t.Fatalf("ListenForShowRequests: %v", err)
	}

	if !NotifyExistingInstance() {
		t.Fatal("NotifyExistingInstance returned false")
	}

	select {
	case <-shown:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for show callback from NotifyExistingInstance")
	}

	lock1.Release()

	lock3, acquired3, err := AcquireSingleInstance()
	if err != nil {
		t.Fatalf("AcquireSingleInstance #3 error: %v", err)
	}
	if !acquired3 || lock3 == nil {
		t.Fatal("expected AcquireSingleInstance to succeed after Release")
	}
	lock3.Release()
}
