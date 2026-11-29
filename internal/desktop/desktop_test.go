//go:build windows

package desktop

import (
	"encoding/binary"
	"testing"

	"portkill/internal/tray"
)

func TestParseHotkey_Valid(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantMods uint32
		wantVK   uint32
		wantNorm string
	}{
		{
			name:     "Ctrl+Shift+P",
			input:    "Ctrl+Shift+P",
			wantMods: modControl | modShift,
			wantVK:   'P',
			wantNorm: "Ctrl+Shift+P",
		},
		{
			name:     "Ctrl+Alt+P",
			input:    "Ctrl+Alt+P",
			wantMods: modControl | modAlt,
			wantVK:   'P',
			wantNorm: "Ctrl+Alt+P",
		},
		{
			name:     "Alt+Shift+P",
			input:    "Alt+Shift+P",
			wantMods: modAlt | modShift,
			wantVK:   'P',
			wantNorm: "Alt+Shift+P",
		},
		{
			name:     "Ctrl+Alt+K",
			input:    "Ctrl+Alt+K",
			wantMods: modControl | modAlt,
			wantVK:   'K',
			wantNorm: "Ctrl+Alt+K",
		},
		{
			name:     "case-insensitive with whitespace",
			input:    "  alt + control + f12 ",
			wantMods: modControl | modAlt,
			wantVK:   0x7B, // VK_F12
			wantNorm: "Ctrl+Alt+F12",
		},
		{
			name:     "Win+Shift+Space",
			input:    "win+shift+space",
			wantMods: modWin | modShift,
			wantVK:   0x20,
			wantNorm: "Shift+Win+Space",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			spec, enabled, err := ParseHotkey(tc.input)
			if err != nil {
				t.Fatalf("ParseHotkey(%q) unexpected error: %v", tc.input, err)
			}
			if !enabled {
				t.Fatalf("ParseHotkey(%q) enabled = false, want true", tc.input)
			}
			if spec.Modifiers != tc.wantMods {
				t.Fatalf("Modifiers = %#x, want %#x", spec.Modifiers, tc.wantMods)
			}
			if spec.VKey != tc.wantVK {
				t.Fatalf("VKey = %#x, want %#x", spec.VKey, tc.wantVK)
			}
			if spec.Normalized != tc.wantNorm {
				t.Fatalf("Normalized = %q, want %q", spec.Normalized, tc.wantNorm)
			}
		})
	}
}

func TestParseHotkey_Disabled(t *testing.T) {
	for _, input := range []string{"", "   ", "none", "NONE", "None", "off", "disabled"} {
		spec, enabled, err := ParseHotkey(input)
		if err != nil {
			t.Fatalf("ParseHotkey(%q) unexpected error: %v", input, err)
		}
		if enabled {
			t.Fatalf("ParseHotkey(%q) enabled = true, want false (spec=%+v)", input, spec)
		}
	}
}

func TestParseHotkey_Invalid(t *testing.T) {
	invalids := []string{
		"P",
		"F12",
		"Ctrl+Shift",
		"Ctrl++P",
		"Ctrl+",
		"+P",
		"Ctrl+Ctrl+P",
		"Ctrl+P+K",
		"Ctrl+NotAKey",
	}
	for _, input := range invalids {
		if _, _, err := ParseHotkey(input); err == nil {
			t.Fatalf("ParseHotkey(%q) expected error, got nil", input)
		}
	}
}

func TestGenerateICO_HeaderAndPayload(t *testing.T) {
	data := tray.GenerateICO()

	if err := tray.ValidateICOHeader(data); err != nil {
		t.Fatalf("ValidateICOHeader failed: %v", err)
	}

	// Verify exact ICO header signature (0, 0, 1, 0) and 1 image entry.
	if data[0] != 0 || data[1] != 0 || data[2] != 1 || data[3] != 0 {
		t.Fatalf("unexpected ICO header bytes: %v", data[:4])
	}
	if count := binary.LittleEndian.Uint16(data[4:6]); count != 1 {
		t.Fatalf("ICO image count = %d, want 1", count)
	}

	// Verify 32x32 32-bpp entry metadata.
	if data[6] != 32 || data[7] != 32 {
		t.Fatalf("ICO dimensions = %dx%d, want 32x32", data[6], data[7])
	}
	if bpp := binary.LittleEndian.Uint16(data[12:14]); bpp != 32 {
		t.Fatalf("ICO BitCount = %d, want 32", bpp)
	}

	const expectedTotal = 6 + 16 + 40 + (32*32*4) + (32*4)
	if len(data) != expectedTotal {
		t.Fatalf("ICO byte length = %d, want %d", len(data), expectedTotal)
	}

	// Center pixel (16, 16) in bottom-up DIB should have opaque alpha = 255.
	pixelStart := 6 + 16 + 40
	centerAlpha := data[pixelStart+((15*32+16)*4)+3]
	if centerAlpha != 255 {
		t.Fatalf("center pixel alpha = %d, want 255", centerAlpha)
	}
}
