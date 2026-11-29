//go:build windows

package desktop

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/frontend"
	"github.com/maksym-t-dev/port-kill/internal/tray"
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
			name:     "default Ctrl+Alt+Shift+P",
			input:    DefaultHotkey,
			wantMods: modControl | modAlt | modShift,
			wantVK:   'P',
			wantNorm: "Ctrl+Alt+Shift+P",
		},
		{
			name:     "reordered Ctrl+Alt+Shift+P",
			input:    "shift+alt+ctrl+p",
			wantMods: modControl | modAlt | modShift,
			wantVK:   'P',
			wantNorm: "Ctrl+Alt+Shift+P",
		},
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

func TestApplyHotkey_UnblocksOnClose(t *testing.T) {
	t.Run("already closed", func(t *testing.T) {
		p := &Popover{closedCh: make(chan struct{})}
		p.markClosed()
		if err := p.ApplyHotkey(DefaultHotkey); err == nil {
			t.Fatal("expected error for closed popover, got nil")
		}
	})

	t.Run("closes while waiting for UI dispatch", func(t *testing.T) {
		dispatched := make(chan struct{}, 1)
		p := &Popover{
			uiThreadID: 0, // guaranteed different from current Win32 thread ID
			closedCh:   make(chan struct{}),
			dispatchFn: func(fn func()) {
				// Simulate a dead/shutting-down message loop that never executes fn.
				dispatched <- struct{}{}
			},
		}

		errCh := make(chan error, 1)
		go func() {
			errCh <- p.ApplyHotkey(DefaultHotkey)
		}()

		select {
		case <-dispatched:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for ApplyHotkey to invoke dispatch")
		}

		p.markClosed()

		select {
		case err := <-errCh:
			if err == nil {
				t.Fatal("expected closed error from ApplyHotkey, got nil")
			}
		case <-time.After(2 * time.Second):
			t.Fatal("ApplyHotkey hung after popover closed")
		}
	})
}

func TestComputePopoverBounds_MultiMonitorAndDPI(t *testing.T) {
	t.Run("primary 1080p at 96 DPI", func(t *testing.T) {
		work := rect{Left: 0, Top: 0, Right: 1920, Bottom: 1040}
		x, y, w, h := computePopoverBounds(work, 96)
		if w != 440 || h != 580 {
			t.Fatalf("size = %dx%d, want 440x580", w, h)
		}
		if x != 1920-440-12 || y != 1040-580-12 {
			t.Fatalf("pos = (%d,%d), want (%d,%d)", x, y, 1920-440-12, 1040-580-12)
		}
	})

	t.Run("secondary left monitor with negative X at 144 DPI", func(t *testing.T) {
		work := rect{Left: -1920, Top: 0, Right: 0, Bottom: 1040}
		x, y, w, h := computePopoverBounds(work, 144)
		// 144/96 = 1.5 -> width=660, height=870, margin=18
		if w != 660 || h != 870 {
			t.Fatalf("size = %dx%d, want 660x870", w, h)
		}
		if x != 0-660-18 || y != 1040-870-18 {
			t.Fatalf("pos = (%d,%d), want (%d,%d)", x, y, -678, 152)
		}
	})

	t.Run("small work area clamps dimensions", func(t *testing.T) {
		work := rect{Left: 100, Top: 50, Right: 400, Bottom: 450}
		x, y, w, h := computePopoverBounds(work, 96)
		if w != 300-24 || h != 400-24 {
			t.Fatalf("clamped size = %dx%d, want %dx%d", w, h, 276, 376)
		}
		if x != 112 || y != 62 {
			t.Fatalf("clamped pos = (%d,%d), want (112,62)", x, y)
		}
	})
}

func TestGetWorkAreaForCursor(t *testing.T) {
	work, _ := getWorkAreaForCursor()
	if work.Right <= work.Left || work.Bottom <= work.Top {
		t.Fatalf("invalid work area returned: %+v", work)
	}
}

func TestFrontendIndexHTML_Loaded(t *testing.T) {
	if strings.TrimSpace(frontend.IndexHTML) == "" {
		t.Fatal("frontend.IndexHTML is empty")
	}
	if !strings.Contains(frontend.IndexHTML, "<title>PortKill</title>") {
		t.Fatal("frontend.IndexHTML does not contain PortKill title")
	}
	if diskHTML, err := os.ReadFile(filepath.Join("..", "..", "frontend", "dist", "index.html")); err == nil && len(diskHTML) > 0 {
		if frontend.IndexHTML != string(diskHTML) {
			t.Fatalf("frontend.IndexHTML does not match built frontend/dist/index.html (got %d bytes, want %d bytes)", len(frontend.IndexHTML), len(diskHTML))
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
