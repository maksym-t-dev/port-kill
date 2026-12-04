// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/maksym-t-dev/port-kill/internal/tray"
)

func main() {
	outPath := flag.String("out", "AppIcon-1024.png", "output PNG path")
	size := flag.Int("size", 1024, "square icon size in pixels")
	flag.Parse()

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "create output directory: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*outPath, tray.GeneratePNGSize(*size), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write icon PNG: %v\n", err)
		os.Exit(1)
	}
}
