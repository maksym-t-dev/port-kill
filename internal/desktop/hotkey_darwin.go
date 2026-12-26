//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package desktop

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	// DefaultHotkey is the default global hotkey used to toggle the PortKill popover.
	DefaultHotkey = "Ctrl+Alt+Shift+P"

	maxHotkeyLen = 128

	// Carbon Event Manager modifier masks (from Carbon/HIToolbox Events.h).
	carbonCmdKey     uint32 = 1 << 8  // cmdKey (0x0100)
	carbonShiftKey   uint32 = 1 << 9  // shiftKey (0x0200)
	carbonOptionKey  uint32 = 1 << 11 // optionKey (0x0800)
	carbonControlKey uint32 = 1 << 12 // controlKey (0x1000)
)

// HotkeySpec describes a parsed macOS Carbon global hotkey combination.
type HotkeySpec struct {
	Modifiers  uint32
	KeyCode    uint32
	Normalized string
}

type carbonKeyEntry struct {
	code  uint32
	label string
}

// macOS ANSI virtual key codes (from HIToolbox/Events.h).
var carbonVirtualKeys = map[string]carbonKeyEntry{
	"a": {0x00, "A"},
	"s": {0x01, "S"},
	"d": {0x02, "D"},
	"f": {0x03, "F"},
	"h": {0x04, "H"},
	"g": {0x05, "G"},
	"z": {0x06, "Z"},
	"x": {0x07, "X"},
	"c": {0x08, "C"},
	"v": {0x09, "V"},
	"b": {0x0B, "B"},
	"q": {0x0C, "Q"},
	"w": {0x0D, "W"},
	"e": {0x0E, "E"},
	"r": {0x0F, "R"},
	"y": {0x10, "Y"},
	"t": {0x11, "T"},
	"1": {0x12, "1"},
	"2": {0x13, "2"},
	"3": {0x14, "3"},
	"4": {0x15, "4"},
	"6": {0x16, "6"},
	"5": {0x17, "5"},
	"=": {0x18, "="}, "equal": {0x18, "="},
	"9": {0x19, "9"},
	"7": {0x1A, "7"},
	"-": {0x1B, "-"}, "minus": {0x1B, "-"},
	"8": {0x1C, "8"},
	"0": {0x1D, "0"},
	"]": {0x1E, "]"},
	"o": {0x1F, "O"},
	"u": {0x20, "U"},
	"[": {0x21, "["},
	"i": {0x22, "I"},
	"p": {0x23, "P"},
	"l": {0x25, "L"},
	"j": {0x26, "J"},
	"'": {0x27, "'"}, "quote": {0x27, "'"},
	"k": {0x28, "K"},
	";": {0x29, ";"}, "semicolon": {0x29, ";"},
	`\`: {0x2A, `\`}, "backslash": {0x2A, `\`},
	",": {0x2B, ","}, "comma": {0x2B, ","},
	"/": {0x2C, "/"}, "slash": {0x2C, "/"},
	"n": {0x2D, "N"},
	"m": {0x2E, "M"},
	".": {0x2F, "."}, "period": {0x2F, "."},
	"`": {0x32, "`"}, "~": {0x32, "`"}, "grave": {0x32, "`"},

	"return":    {0x24, "Enter"},
	"enter":     {0x24, "Enter"},
	"tab":       {0x30, "Tab"},
	"space":     {0x31, "Space"},
	"backspace": {0x33, "Backspace"},
	"esc":       {0x35, "Esc"},
	"escape":    {0x35, "Esc"},
	"delete":    {0x75, "Delete"},
	"del":       {0x75, "Delete"},
	"home":      {0x73, "Home"},
	"end":       {0x77, "End"},
	"pageup":    {0x74, "PageUp"},
	"pgup":      {0x74, "PageUp"},
	"pagedown":  {0x79, "PageDown"},
	"pgdn":      {0x79, "PageDown"},
	"left":      {0x7B, "Left"},
	"right":     {0x7C, "Right"},
	"down":      {0x7D, "Down"},
	"up":        {0x7E, "Up"},

	"f1":  {0x7A, "F1"},
	"f2":  {0x78, "F2"},
	"f3":  {0x63, "F3"},
	"f4":  {0x76, "F4"},
	"f5":  {0x60, "F5"},
	"f6":  {0x61, "F6"},
	"f7":  {0x62, "F7"},
	"f8":  {0x64, "F8"},
	"f9":  {0x65, "F9"},
	"f10": {0x6D, "F10"},
	"f11": {0x67, "F11"},
	"f12": {0x6F, "F12"},
	"f13": {0x69, "F13"},
	"f14": {0x6B, "F14"},
	"f15": {0x71, "F15"},
	"f16": {0x6A, "F16"},
	"f17": {0x40, "F17"},
	"f18": {0x4F, "F18"},
	"f19": {0x50, "F19"},
	"f20": {0x5A, "F20"},
}

// ParseHotkey parses a hotkey string such as "Ctrl+Alt+Shift+P", "Cmd+Shift+P", or "none".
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
	var keyCode uint32
	var hasKey bool
	var keyLabel string

	for _, part := range parts {
		token := strings.TrimSpace(part)
		if token == "" {
			return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: empty key token", raw)
		}

		lower := strings.ToLower(token)
		switch lower {
		case "ctrl", "control":
			if mods&carbonControlKey != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Ctrl modifier", raw)
			}
			mods |= carbonControlKey
			continue
		case "alt", "opt", "option":
			if mods&carbonOptionKey != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Alt/Option modifier", raw)
			}
			mods |= carbonOptionKey
			continue
		case "shift":
			if mods&carbonShiftKey != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Shift modifier", raw)
			}
			mods |= carbonShiftKey
			continue
		case "cmd", "command", "super", "meta", "win":
			if mods&carbonCmdKey != 0 {
				return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: duplicate Cmd modifier", raw)
			}
			mods |= carbonCmdKey
			continue
		}

		entry, ok := carbonVirtualKeys[lower]
		if !ok {
			return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: unsupported key %q", raw, token)
		}
		if hasKey {
			return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: multiple main keys", raw)
		}
		keyCode = entry.code
		keyLabel = entry.label
		hasKey = true
	}

	if mods == 0 {
		return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: at least one modifier (Ctrl, Alt/Option, Shift, Cmd) is required", raw)
	}
	if !hasKey {
		return HotkeySpec{}, false, fmt.Errorf("invalid hotkey %q: missing main key", raw)
	}

	return HotkeySpec{
		Modifiers:  mods,
		KeyCode:    keyCode,
		Normalized: formatHotkey(mods, keyLabel),
	}, true, nil
}

func formatHotkey(mods uint32, keyLabel string) string {
	var parts []string
	if mods&carbonControlKey != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&carbonOptionKey != 0 {
		parts = append(parts, "Alt")
	}
	if mods&carbonShiftKey != 0 {
		parts = append(parts, "Shift")
	}
	if mods&carbonCmdKey != 0 {
		parts = append(parts, "Cmd")
	}
	parts = append(parts, keyLabel)
	return strings.Join(parts, "+")
}
