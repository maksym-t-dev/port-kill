//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"os"
	"path/filepath"
	"strings"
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

	t.Run("rejects C1 controls in autostart path", func(t *testing.T) {
		for _, bad := range []string{
			"/Applications/PortKill\u0085/portkill-tray",
			"/Applications/PortKill\u009b/portkill-tray",
		} {
			if err := validateAutostartPath(bad); err == nil {
				t.Fatalf("validateAutostartPath(%q) expected error, got nil", bad)
			}
		}
	})

	t.Run("IsAutostartEnabled rejects oversized plist", func(t *testing.T) {
		tmpHome := t.TempDir()
		t.Setenv("HOME", tmpHome)
		plistPath, err := launchAgentPath()
		if err != nil {
			t.Fatalf("launchAgentPath: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(plistPath), 0o700); err != nil {
			t.Fatalf("mkdir LaunchAgents: %v", err)
		}
		oversized := append(append([]byte(nil), plist...), []byte(strings.Repeat(" ", maxLaunchAgentPlistBytes+1))...)
		if err := os.WriteFile(plistPath, oversized, 0o600); err != nil {
			t.Fatalf("write oversized plist: %v", err)
		}
		enabled, err := IsAutostartEnabled()
		if err != nil {
			t.Fatalf("IsAutostartEnabled unexpected error: %v", err)
		}
		if enabled {
			t.Fatal("expected IsAutostartEnabled to reject oversized plist (>64 KiB)")
		}
	})
}

func TestEnsurePrivateDirAndSocketFallbackDarwin(t *testing.T) {
	tmp := t.TempDir()
	privDir := filepath.Join(tmp, "private")
	if err := ensurePrivateDir(privDir); err != nil {
		t.Fatalf("ensurePrivateDir(%q) failed: %v", privDir, err)
	}
	info, err := os.Lstat(privDir)
	if err != nil {
		t.Fatalf("Lstat(%q): %v", privDir, err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("ensurePrivateDir perms = %o, want 700", info.Mode().Perm())
	}

	target := filepath.Join(tmp, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatalf("Mkdir target: %v", err)
	}
	linkDir := filepath.Join(tmp, "symlink-dir")
	if err := os.Symlink(target, linkDir); err == nil {
		if err := ensurePrivateDir(linkDir); err == nil {
			t.Fatal("expected ensurePrivateDir to reject symlinked directory")
		}
	}

	shortDir, err := os.MkdirTemp("/tmp", "pk-*")
	if err != nil {
		t.Fatalf("MkdirTemp(/tmp): %v", err)
	}
	t.Cleanup(func() {
		_ = os.RemoveAll(shortDir)
	})
	if len(filepath.Join(shortDir, instanceSockFileName)) >= 100 {
		t.Fatalf("expected shortDir socket path < 100 bytes, got %q", filepath.Join(shortDir, instanceSockFileName))
	}
	shortSock := instanceSocketPath(shortDir)
	if shortSock != filepath.Join(shortDir, instanceSockFileName) {
		t.Fatalf("expected short socket path %q, got %q", filepath.Join(shortDir, instanceSockFileName), shortSock)
	}

	longDir := filepath.Join(tmp, strings.Repeat("d", 110))
	fallbackSock := instanceSocketPath(longDir)
	if fallbackSock == "" || len(fallbackSock) >= 100 {
		t.Fatalf("expected valid short fallback socket path, got %q (len=%d)", fallbackSock, len(fallbackSock))
	}
	if !strings.HasPrefix(fallbackSock, "/tmp/pk-") {
		t.Fatalf("expected fallback socket path under /tmp/pk-*, got %q", fallbackSock)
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
