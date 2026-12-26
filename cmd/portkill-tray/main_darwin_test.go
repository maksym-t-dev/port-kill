//go:build darwin

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"slices"
	"testing"
)

func TestBuildTerminalTUICommand(t *testing.T) {
	const binPath = "/Applications/PortKill.app/Contents/MacOS/portkill"
	cmd, err := buildTerminalTUICommand(binPath)
	if err != nil {
		t.Fatalf("buildTerminalTUICommand(%q) unexpected error: %v", binPath, err)
	}
	if cmd.Path != "/usr/bin/osascript" {
		t.Fatalf("cmd.Path = %q, want /usr/bin/osascript", cmd.Path)
	}
	if !slices.Contains(cmd.Args, "on run argv") {
		t.Fatalf("expected 'on run argv' in osascript args, got %v", cmd.Args)
	}
	sepIdx := slices.Index(cmd.Args, "--")
	if sepIdx < 0 || sepIdx+1 >= len(cmd.Args) || cmd.Args[sepIdx+1] != binPath {
		t.Fatalf("expected '-- %s' terminator at end of args, got %v", binPath, cmd.Args)
	}

	invalids := []struct {
		name string
		path string
	}{
		{name: "empty", path: ""},
		{name: "relative", path: "bin/portkill"},
		{name: "LF", path: "/usr/local/bin/portkill\n"},
		{name: "CR", path: "/usr/local/bin/portkill\r"},
		{name: "NUL", path: "/usr/local/bin/portkill\x00"},
		{name: "ESC", path: "/usr/local/bin/portkill\x1b"},
		{name: "BiDi RLO", path: "/usr/local/bin/port\u202Ekill"},
		{name: "BiDi LRI", path: "/usr/local/bin/port\u2066kill"},
	}
	for _, tc := range invalids {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := buildTerminalTUICommand(tc.path); err == nil {
				t.Fatalf("buildTerminalTUICommand(%q) succeeded with %+v, want error", tc.path, got)
			}
		})
	}
}
