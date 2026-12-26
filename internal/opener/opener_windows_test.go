//go:build windows

// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package opener

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveExplorerPath(t *testing.T) {
	got, err := resolveExplorerPath()
	if err != nil {
		t.Fatalf("resolveExplorerPath() unexpected error: %v", err)
	}
	if !filepath.IsAbs(got) {
		t.Fatalf("expected absolute path, got %q", got)
	}
	if isUNCPath(got) {
		t.Fatalf("expected non-UNC path, got %q", got)
	}
	if !strings.EqualFold(filepath.Base(got), "explorer.exe") {
		t.Fatalf("expected explorer.exe basename, got %q", got)
	}
	info, err := os.Stat(got)
	if err != nil || info.IsDir() {
		t.Fatalf("expected existing regular file at %q (err=%v)", got, err)
	}
}
