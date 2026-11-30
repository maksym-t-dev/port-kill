//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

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

	const expectedTotal = 6 + 16 + 40 + (32 * 32 * 4) + (32 * 4)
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

func TestShowPopoverMsg(t *testing.T) {
	msg1 := showPopoverMsg()
	msg2 := showPopoverMsg()
	if msg1 == 0 {
		t.Fatal("showPopoverMsg() = 0, want non-zero message ID")
	}
	if msg1 != msg2 {
		t.Fatalf("showPopoverMsg() not stable: %#x != %#x", msg1, msg2)
	}
	if (msg1 < 0xC000 || msg1 > 0xFFFF) && msg1 != wmApp+1 {
		t.Fatalf("showPopoverMsg() = %#x, expected registered Win32 message (0xC000..0xFFFF) or fallback wmApp+1", msg1)
	}
}

func TestFormatAutostartCommand(t *testing.T) {
	t.Run("formats path with single backslashes and quotes", func(t *testing.T) {
		input := `C:\Program Files\PortKill\portkill-tray.exe`
		got, err := formatAutostartCommand(input)
		if err != nil {
			t.Fatalf("formatAutostartCommand(%q) unexpected error: %v", input, err)
		}
		want := `"C:\Program Files\PortKill\portkill-tray.exe"`
		if got != want {
			t.Fatalf("formatAutostartCommand(%q) = %q, want %q", input, got, want)
		}
		if strings.Contains(got, `\\`) {
			t.Fatalf("formatAutostartCommand(%q) unexpectedly doubled backslashes: %q", input, got)
		}
	})

	t.Run("formats existing file path without doubled backslashes", func(t *testing.T) {
		dir := t.TempDir()
		exe := filepath.Join(dir, "portkill-tray.exe")
		if err := os.WriteFile(exe, []byte("stub"), 0o600); err != nil {
			t.Fatalf("write stub exe: %v", err)
		}
		got, err := formatAutostartCommand(exe)
		if err != nil {
			t.Fatalf("formatAutostartCommand(%q) unexpected error: %v", exe, err)
		}
		if !strings.HasPrefix(got, `"`) || !strings.HasSuffix(got, `"`) {
			t.Fatalf("formatted command %q must be double-quoted", got)
		}
		inner := got[1 : len(got)-1]
		if !sameExecutablePath(inner, exe) {
			t.Fatalf("formatted path %q does not match %q", inner, exe)
		}
		if !strings.HasPrefix(inner, `\\`) && strings.Contains(inner, `\\`) {
			t.Fatalf("formatted path %q contains doubled backslashes", inner)
		}
	})

	t.Run("rejects empty quotes and control characters", func(t *testing.T) {
		invalids := []string{
			"",
			"   ",
			`C:\bad"quote\portkill-tray.exe`,
			"C:\\bad\nnewline\\portkill-tray.exe",
			"C:\\bad\rreturn\\portkill-tray.exe",
			"C:\\bad\ttab\\portkill-tray.exe",
			"C:\\bad\x00nul\\portkill-tray.exe",
			"C:\\bad\x7fdel\\portkill-tray.exe",
		}
		for _, input := range invalids {
			if got, err := formatAutostartCommand(input); err == nil {
				t.Fatalf("formatAutostartCommand(%q) succeeded with %q, want error", input, got)
			}
		}
	})
}

func TestParseAutostartExecutable(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		want   string
		wantOK bool
	}{
		{
			name:   "quoted executable",
			input:  `"C:\Program Files\PortKill\portkill-tray.exe"`,
			want:   `C:\Program Files\PortKill\portkill-tray.exe`,
			wantOK: true,
		},
		{
			name:   "quoted executable with arguments and outer whitespace",
			input:  `  "C:\Program Files\PortKill\portkill-tray.exe" --minimized  `,
			want:   `C:\Program Files\PortKill\portkill-tray.exe`,
			wantOK: true,
		},
		{
			name:   "unquoted executable",
			input:  `C:\PortKill\portkill-tray.exe`,
			want:   `C:\PortKill\portkill-tray.exe`,
			wantOK: true,
		},
		{
			name:   "unquoted executable with arguments",
			input:  `C:\PortKill\portkill-tray.exe --minimized`,
			want:   `C:\PortKill\portkill-tray.exe`,
			wantOK: true,
		},
		{
			name:   "empty string",
			input:  "",
			wantOK: false,
		},
		{
			name:   "whitespace only",
			input:  "   \t ",
			wantOK: false,
		},
		{
			name:   "empty quotes",
			input:  `""`,
			wantOK: false,
		},
		{
			name:   "whitespace inside quotes",
			input:  `"   "`,
			wantOK: false,
		},
		{
			name:   "unterminated quote",
			input:  `"C:\Program Files\PortKill\portkill-tray.exe`,
			wantOK: false,
		},
		{
			name:   "unexpected suffix without whitespace after quote",
			input:  `"C:\PortKill\portkill-tray.exe"extra`,
			wantOK: false,
		},
		{
			name:   "control char inside command",
			input:  "\"C:\\PortKill\\portkill-tray.exe\"\n--bad",
			wantOK: false,
		},
		{
			name:   "embedded quote in unquoted executable",
			input:  `C:\Port"Kill\portkill-tray.exe`,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := parseAutostartExecutable(tc.input)
			if ok != tc.wantOK {
				t.Fatalf("parseAutostartExecutable(%q) ok = %v, want %v (got=%q)", tc.input, ok, tc.wantOK, got)
			}
			if ok && got != tc.want {
				t.Fatalf("parseAutostartExecutable(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestIsValidAutostartCommand(t *testing.T) {
	tmpDir := t.TempDir()
	selfExe := filepath.Join(tmpDir, "custom-tray.exe")
	namedDir := filepath.Join(tmpDir, "with spaces")
	if err := os.MkdirAll(namedDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	namedExe := filepath.Join(namedDir, "portkill-tray.exe")
	otherExe := filepath.Join(tmpDir, "unrelated.exe")
	subDir := filepath.Join(tmpDir, "portkill-tray.exe.dir")
	missingExe := filepath.Join(tmpDir, "missing", "portkill-tray.exe")

	for _, f := range []string{selfExe, namedExe, otherExe} {
		if err := os.WriteFile(f, []byte("mz"), 0o600); err != nil {
			t.Fatalf("write stub %q: %v", f, err)
		}
	}
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", subDir, err)
	}

	tests := []struct {
		name     string
		raw      string
		selfPath string
		want     bool
	}{
		{
			name:     "quoted matching selfPath",
			raw:      `"` + selfExe + `"`,
			selfPath: selfExe,
			want:     true,
		},
		{
			name:     "quoted matching selfPath with args and different case",
			raw:      `"` + strings.ToUpper(selfExe) + `" --tray`,
			selfPath: selfExe,
			want:     true,
		},
		{
			name:     "quoted portkill-tray.exe with spaces and different selfPath",
			raw:      `"` + namedExe + `"`,
			selfPath: selfExe,
			want:     true,
		},
		{
			name:     "quoted portkill-tray.exe with empty selfPath",
			raw:      `"` + namedExe + `"`,
			selfPath: "",
			want:     true,
		},
		{
			name:     "empty command",
			raw:      "",
			selfPath: selfExe,
			want:     false,
		},
		{
			name:     "missing target",
			raw:      `"` + missingExe + `"`,
			selfPath: selfExe,
			want:     false,
		},
		{
			name:     "missing target even if matching selfPath string",
			raw:      `"` + missingExe + `"`,
			selfPath: missingExe,
			want:     false,
		},
		{
			name:     "unrelated existing executable",
			raw:      `"` + otherExe + `"`,
			selfPath: selfExe,
			want:     false,
		},
		{
			name:     "directory instead of file",
			raw:      `"` + subDir + `"`,
			selfPath: selfExe,
			want:     false,
		},
		{
			name:     "unterminated quote",
			raw:      `"` + namedExe,
			selfPath: selfExe,
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isValidAutostartCommand(tc.raw, tc.selfPath); got != tc.want {
				t.Fatalf("isValidAutostartCommand(%q, %q) = %v, want %v", tc.raw, tc.selfPath, got, tc.want)
			}
		})
	}
}

func TestSameExecutablePathAndProcess(t *testing.T) {
	tmpDir := t.TempDir()
	exeA := filepath.Join(tmpDir, "portkill-tray.exe")
	exeB := filepath.Join(tmpDir, "other.exe")
	if err := os.WriteFile(exeA, []byte("a"), 0o600); err != nil {
		t.Fatalf("write exeA: %v", err)
	}
	if err := os.WriteFile(exeB, []byte("b"), 0o600); err != nil {
		t.Fatalf("write exeB: %v", err)
	}

	if !sameExecutablePath(exeA, strings.ToUpper(exeA)) {
		t.Fatalf("expected case-insensitive match for %q", exeA)
	}
	unclean := filepath.Join(tmpDir, ".", "sub", "..", "portkill-tray.exe")
	if !sameExecutablePath(exeA, unclean) {
		t.Fatalf("expected cleaned path %q to match %q", unclean, exeA)
	}
	if sameExecutablePath(exeA, exeB) {
		t.Fatalf("expected different files %q and %q not to match", exeA, exeB)
	}
	if sameExecutablePath("", exeA) || sameExecutablePath(exeA, "") {
		t.Fatal("expected empty path not to match")
	}

	if !isSameExecutableProcess(uint32(os.Getpid())) {
		t.Fatal("expected current process PID to match os.Executable()")
	}
	if isSameExecutableProcess(0) {
		t.Fatal("expected PID 0 to return false")
	}
	if isSameExecutableProcess(^uint32(0)) {
		t.Fatal("expected invalid PID to return false")
	}
}

func TestRunOnUI_ClosedBeforeCallbackRuns(t *testing.T) {
	var queued []func()
	p := &Popover{
		uiThreadID: 0, // force dispatchFn path
		closedCh:   make(chan struct{}),
		dispatchFn: func(fn func()) {
			queued = append(queued, fn)
		},
	}

	runOnUICalled := false
	p.runOnUI(func() {
		runOnUICalled = true
	})

	forceCalled := false
	p.runOnUIForce(func() {
		forceCalled = true
	})

	p.markClosed()
	for _, fn := range queued {
		fn()
	}

	if runOnUICalled {
		t.Fatal("runOnUI callback executed after popover was marked closed")
	}
	if !forceCalled {
		t.Fatal("runOnUIForce callback did not execute after popover was marked closed")
	}
}

func TestApplyHotkeyOnUIThread_ClearsStateWhenRestoreFails(t *testing.T) {
	oldSpec, ok, err := ParseHotkey(DefaultHotkey)
	if err != nil || !ok {
		t.Fatalf("ParseHotkey(%q) failed: ok=%v err=%v", DefaultHotkey, ok, err)
	}
	newSpec, ok, err := ParseHotkey("Ctrl+Alt+K")
	if err != nil || !ok {
		t.Fatalf("ParseHotkey(Ctrl+Alt+K) failed: ok=%v err=%v", ok, err)
	}

	p := &Popover{
		hwnd:       0, // causes RegisterWindowHotkey for both newSpec and restoring oldSpec to fail
		hasHotkey:  true,
		hotkeySpec: oldSpec,
	}

	if err := p.applyHotkeyOnUIThread(newSpec, true); err == nil {
		t.Fatal("expected error registering hotkey on null HWND, got nil")
	}
	if p.hasHotkey {
		t.Fatal("expected hasHotkey = false when restoring oldSpec fails")
	}
	if p.hotkeySpec != (HotkeySpec{}) {
		t.Fatalf("expected hotkeySpec to be cleared, got %+v", p.hotkeySpec)
	}
}
