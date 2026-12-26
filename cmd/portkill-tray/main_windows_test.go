//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"path/filepath"
	"testing"
)

func TestValidateLauncherExecutable(t *testing.T) {
	validExe := filepath.Join(t.TempDir(), "portkill.exe")
	if err := validateLauncherExecutable(validExe); err != nil {
		t.Fatalf("validateLauncherExecutable(%q) unexpected error: %v", validExe, err)
	}

	invalids := []struct {
		name string
		path string
	}{
		{name: "empty", path: ""},
		{name: "whitespace", path: "   "},
		{name: "relative", path: `bin\portkill.exe`},
		{name: "relative dot", path: `.\portkill.exe`},
		{name: "UNC backslash", path: `\\server\share\portkill.exe`},
		{name: "UNC forward slash", path: "//server/share/portkill.exe"},
		{name: "NUL control char", path: validExe + "\x00"},
		{name: "newline control char", path: validExe + "\n"},
		{name: "C1 control char", path: validExe + "\u0085"},
		{name: "invalid UTF-8", path: validExe + "\xff"},
	}

	for _, tc := range invalids {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateLauncherExecutable(tc.path); err == nil {
				t.Fatalf("validateLauncherExecutable(%q) expected error, got nil", tc.path)
			}
		})
	}
}
