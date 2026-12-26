//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

const (
	// DefaultHotkey is the default global hotkey used to toggle the PortKill popover.
	DefaultHotkey = "Ctrl+Alt+Shift+P"

	maxHotkeyLen = 128

	modAlt      uint32 = 0x0001
	modControl  uint32 = 0x0002
	modShift    uint32 = 0x0004
	modWin      uint32 = 0x0008
	modNoRepeat uint32 = 0x4000

	errHotkeyAlreadyRegistered syscall.Errno = 1409
)

var (
	procRegisterHotKey   = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey = user32.NewProc("UnregisterHotKey")
)

// HotkeySpec describes a parsed Win32 global hotkey combination.
type HotkeySpec struct {
	Modifiers  uint32
	VKey       uint32
	Normalized string
}

var namedVirtualKeys = map[string]struct {
	vk    uint32
	label string
}{
	"space":     {vk: 0x20, label: "Space"},
	"tab":       {vk: 0x09, label: "Tab"},
	"enter":     {vk: 0x0D, label: "Enter"},
	"return":    {vk: 0x0D, label: "Enter"},
	"esc":       {vk: 0x1B, label: "Esc"},
	"escape":    {vk: 0x1B, label: "Esc"},
	"backspace": {vk: 0x08, label: "Backspace"},
	"delete":    {vk: 0x2E, label: "Delete"},
	"del":       {vk: 0x2E, label: "Delete"},
	"insert":    {vk: 0x2D, label: "Insert"},
	"ins":       {vk: 0x2D, label: "Insert"},
	"home":      {vk: 0x24, label: "Home"},
	"end":       {vk: 0x23, label: "End"},
	"pageup":    {vk: 0x21, label: "PageUp"},
	"pgup":      {vk: 0x21, label: "PageUp"},
	"pagedown":  {vk: 0x22, label: "PageDown"},
	"pgdn":      {vk: 0x22, label: "PageDown"},
	"up":        {vk: 0x26, label: "Up"},
	"down":      {vk: 0x28, label: "Down"},
	"left":      {vk: 0x25, label: "Left"},
	"right":     {vk: 0x27, label: "Right"},
	"grave":     {vk: 0xC0, label: "`"},
	"`":         {vk: 0xC0, label: "`"},
	"~":         {vk: 0xC0, label: "`"},
	"minus":     {vk: 0xBD, label: "-"},
	"-":         {vk: 0xBD, label: "-"},
	"equal":     {vk: 0xBB, label: "="},
	"=":         {vk: 0xBB, label: "="},
	"slash":     {vk: 0xBF, label: "/"},
	"/":         {vk: 0xBF, label: "/"},
	"backslash": {vk: 0xDC, label: `\`},
	`\`:         {vk: 0xDC, label: `\`},
	"semicolon": {vk: 0xBA, label: ";"},
	";":         {vk: 0xBA, label: ";"},
	"quote":     {vk: 0xDE, label: "'"},
	"'":         {vk: 0xDE, label: "'"},
	"comma":     {vk: 0xBC, label: ","},
	",":         {vk: 0xBC, label: ","},
	"period":    {vk: 0xBE, label: "."},
	".":         {vk: 0xBE, label: "."},
	"[":         {vk: 0xDB, label: "["},
	"]":         {vk: 0xDD, label: "]"},
}

// ParseHotkey parses a hotkey string such as "Ctrl+Alt+Shift+P" or "none".
// When disabled ("", "none", "off", "disabled"), enabled is false and err is nil.
func ParseHotkey(raw string) (spec HotkeySpec, enabled bool, err error) {
	if len(raw) > maxHotkeyLen {
		return HotkeySpec{}, false, errors.New("invalid hotkey: exceeds maximum length")
	}
	if !utf8.ValidString(raw) {
		return HotkeySpec{}, false, errors.New("invalid hotkey: contains invalid UTF-8")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return HotkeySpec{}, false, errors.New("invalid hotkey: contains control characters")
		}
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" ||
		strings.EqualFold(trimmed, "none") ||
		strings.EqualFold(trimmed, "off") ||
		strings.EqualFold(trimmed, "disabled") {
		return HotkeySpec{}, false, nil
	}

	parts := strings.Split(trimmed, "+")
	var mods uint32
	var vk uint32
	var keyLabel string

	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: empty key token", raw)
		}

		lower := strings.ToLower(token)
		switch lower {
		case "ctrl", "control":
			if mods&modControl != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Ctrl modifier", raw)
			}
			mods |= modControl
			continue
		case "alt":
			if mods&modAlt != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Alt modifier", raw)
			}
			mods |= modAlt
			continue
		case "shift":
			if mods&modShift != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Shift modifier", raw)
			}
			mods |= modShift
			continue
		case "win", "super", "meta":
			if mods&modWin != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Win modifier", raw)
			}
			mods |= modWin
			continue
		}

		parsedVK, label, ok := parseMainKey(lower)
		if !ok {
			return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: unsupported key %q", raw, token)
		}
		if vk != 0 {
			return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: multiple main keys", raw)
		}
		vk = parsedVK
		keyLabel = label
	}

	if mods == 0 {
		return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: at least one modifier (Ctrl, Alt, Shift, Win) is required", raw)
	}
	if vk == 0 {
		return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: missing main key", raw)
	}

	return HotkeySpec{
		Modifiers:  mods,
		VKey:       vk,
		Normalized: formatHotkey(mods, keyLabel),
	}, true, nil
}

func parseMainKey(lower string) (uint32, string, bool) {
	if len(lower) == 1 {
		ch := lower[0]
		if ch >= 'a' && ch <= 'z' {
			upper := strings.ToUpper(lower)
			return uint32(upper[0]), upper, true
		}
		if ch >= '0' && ch <= '9' {
			return uint32(ch), lower, true
		}
	}

	if strings.HasPrefix(lower, "f") && len(lower) >= 2 && len(lower) <= 3 {
		if n, err := strconv.Atoi(lower[1:]); err == nil && n >= 1 && n <= 24 {
			return uint32(0x70 + n - 1), fmt.Sprintf("F%d", n), true
		}
	}

	if entry, ok := namedVirtualKeys[lower]; ok {
		return entry.vk, entry.label, true
	}
	return 0, "", false
}

func formatHotkey(mods uint32, keyLabel string) string {
	var parts []string
	if mods&modControl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&modAlt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&modShift != 0 {
		parts = append(parts, "Shift")
	}
	if mods&modWin != 0 {
		parts = append(parts, "Win")
	}
	parts = append(parts, keyLabel)
	return strings.Join(parts, "+")
}

// RegisterWindowHotkey registers spec on hwnd using MOD_NOREPEAT.
func RegisterWindowHotkey(hwnd windows.HWND, id int, spec HotkeySpec) error {
	if hwnd == 0 {
		return errors.New("cannot register hotkey without valid window handle")
	}
	r1, _, lastErr := procRegisterHotKey.Call(
		uintptr(hwnd),
		uintptr(id),
		uintptr(spec.Modifiers|modNoRepeat),
		uintptr(spec.VKey),
	)
	if r1 == 0 {
		if errors.Is(lastErr, errHotkeyAlreadyRegistered) {
			return fmt.Errorf("hotkey %s is already in use by another application", spec.Normalized)
		}
		return fmt.Errorf("register hotkey %s: %w", spec.Normalized, lastErr)
	}
	return nil
}

// UnregisterWindowHotkey removes a previously registered hotkey from hwnd.
func UnregisterWindowHotkey(hwnd windows.HWND, id int) error {
	if hwnd == 0 {
		return nil
	}
	r1, _, lastErr := procUnregisterHotKey.Call(uintptr(hwnd), uintptr(id))
	if r1 == 0 {
		return fmt.Errorf("unregister hotkey: %w", lastErr)
	}
	return nil
}
