// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package opener

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuildPortURL(t *testing.T) {
	tests := []struct {
		name      string
		localAddr string
		port      uint32
		tag       string
		proc      string
		cmdline   string
		want      string
		wantErr   bool
	}{
		{
			name:      "wildcard ipv4 normalizes to localhost",
			localAddr: "0.0.0.0",
			port:      3000,
			want:      "http://localhost:3000",
		},
		{
			name:      "wildcard ipv6 normalizes to localhost",
			localAddr: "::",
			port:      5173,
			want:      "http://localhost:5173",
		},
		{
			name:      "bracketed loopback ipv6 normalizes to localhost",
			localAddr: "[::1]",
			port:      8080,
			want:      "http://localhost:8080",
		},
		{
			name:      "empty localAddr normalizes to localhost",
			localAddr: "",
			port:      3000,
			want:      "http://localhost:3000",
		},
		{
			name:      "port 80 omits default port",
			localAddr: "127.0.0.1",
			port:      80,
			want:      "http://localhost",
		},
		{
			name:      "port 443 uses https and omits default port",
			localAddr: "0.0.0.0",
			port:      443,
			want:      "https://localhost",
		},
		{
			name:      "port 8443 uses https",
			localAddr: "127.0.0.1",
			port:      8443,
			want:      "https://localhost:8443",
		},
		{
			name:      "cmdline --https switches to https",
			localAddr: "127.0.0.1",
			port:      5173,
			cmdline:   "node vite --https --port 5173",
			want:      "https://localhost:5173",
		},
		{
			name:      "tag https hint switches to https",
			localAddr: "127.0.0.1",
			port:      3443,
			tag:       "HTTPS Proxy",
			want:      "https://localhost:3443",
		},
		{
			name:      "non-loopback LAN ipv4 preserved",
			localAddr: "192.168.1.42",
			port:      8000,
			want:      "http://192.168.1.42:8000",
		},
		{
			name:      "non-loopback ipv6 bracketed",
			localAddr: "fe80::1%eth0",
			port:      9000,
			want:      "http://[fe80::1]:9000",
		},
		{
			name:      "port 0 rejected",
			localAddr: "127.0.0.1",
			port:      0,
			wantErr:   true,
		},
		{
			name:      "port > 65535 rejected",
			localAddr: "127.0.0.1",
			port:      70000,
			wantErr:   true,
		},
		{
			name:      "injection in localAddr rejected",
			localAddr: "127.0.0.1/evil",
			port:      3000,
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildPortURL(tc.localAddr, tc.port, tc.tag, tc.proc, tc.cmdline)
			if (err != nil) != tc.wantErr {
				t.Fatalf("BuildPortURL() err=%v, wantErr=%v (got=%q)", err, tc.wantErr, got)
			}
			if !tc.wantErr && got != tc.want {
				t.Fatalf("BuildPortURL() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateHTTPURL(t *testing.T) {
	validCases := []string{
		"http://localhost:3000",
		"  http://localhost:3000  ",
		"https://localhost:8443/app",
		"HTTP://127.0.0.1:8080",
		"http://localhost:3000/path%20encoded",
	}
	for _, raw := range validCases {
		if _, err := ValidateHTTPURL(raw); err != nil {
			t.Errorf("ValidateHTTPURL(%q) unexpected error: %v", raw, err)
		}
	}

	invalidCases := []string{
		"",
		"file:///C:/Windows/System32/calc.exe",
		"javascript:alert(1)",
		"ftp://localhost:21",
		"http://",
		"http://localhost:3000\r\nX-Inject: 1",
		"http://localhost:3000\x00",
		"http://localhost:3000\x7f",
		"http://localhost:3000/\u0080",
		"http://localhost:3000/\u0085",
		"http://localhost:3000/\u009f",
		"http://localhost:3000/\xff",
		"http://localhost:3000/a b",
		"http://localhost:3000/\u00a0/foo",
		"http://localhost:3000/?q=\"evil\"",
		"http://localhost:3000/?q='evil'",
		"http://localhost:3000/\\evil",
		"http://localhost:3000/<script>",
		"http://localhost:3000/?q=>evil",
		"http://localhost:3000/?q=`id`",
		"http://localhost:99999",
		"https://user:pass@github.com/maksym-t-dev/port-kill",
		"https://user@github.com/maksym-t-dev/port-kill",
		"http://localhost:3000/\u202Eevil",
		"http://localhost:3000/\u2066evil",
	}
	for _, raw := range invalidCases {
		if got, err := ValidateHTTPURL(raw); err == nil {
			t.Errorf("ValidateHTTPURL(%q) = %q, expected error", raw, got)
		}
	}
	if got, err := ValidateHTTPURL("HTTPS://LOCALHOST:8443/App"); err != nil || got != "https://localhost:8443/App" {
		t.Errorf("ValidateHTTPURL(uppercase host) = (%q, %v), want (%q, nil)", got, err, "https://localhost:8443/App")
	}
}

func TestValidateFolder(t *testing.T) {
	dir := t.TempDir()
	wantDir := filepath.Clean(dir)
	if r, err := filepath.EvalSymlinks(dir); err == nil {
		wantDir = filepath.Clean(r)
	}
	got, err := ValidateFolder(dir)
	if err != nil {
		t.Fatalf("ValidateFolder(%q) unexpected error: %v", dir, err)
	}
	if got != wantDir {
		t.Fatalf("ValidateFolder() = %q, want %q", got, wantDir)
	}

	filePath := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if _, err := ValidateFolder(filePath); err == nil {
		t.Fatal("expected error for regular file path")
	}

	if _, err := ValidateFolder(filepath.Join(dir, "does-not-exist")); err == nil {
		t.Fatal("expected error for non-existent folder")
	}

	invalidPaths := []struct {
		name string
		path string
	}{
		{name: "empty", path: ""},
		{name: "whitespace", path: "   "},
		{name: "newline control", path: dir + "\n"},
		{name: "del control", path: dir + "\x7f"},
		{name: "c1 nel control", path: dir + "\u0085"},
		{name: "c1 csi control", path: dir + "\u009b"},
		{name: "invalid utf8", path: dir + "\xff"},
		{name: "unc backslash", path: `\\server\share`},
		{name: "unc backslash subpath", path: `\\server\share\folder`},
		{name: "unc forward slash", path: "//server/share"},
		{name: "unc forward slash subpath", path: "//server/share/folder"},
		{name: "leading dash", path: "-rf"},
		{name: "leading dash single", path: "-"},
		{name: "trimmed leading dash", path: "  -flag"},
		{name: "relative dot", path: "."},
		{name: "relative parent", path: ".."},
		{name: "relative subpath", path: "relative/subdir"},
	}
	for _, tc := range invalidPaths {
		t.Run(tc.name, func(t *testing.T) {
			if gotPath, err := ValidateFolder(tc.path); err == nil {
				t.Fatalf("ValidateFolder(%q) = %q, expected error", tc.path, gotPath)
			}
		})
	}

	t.Run("existing relative directory rejected", func(t *testing.T) {
		relDir := filepath.Join(dir, "relsubdir")
		if err := os.Mkdir(relDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		t.Chdir(dir)
		if gotPath, err := ValidateFolder("relsubdir"); err == nil {
			t.Fatalf("ValidateFolder(relative existing dir) = %q, expected error", gotPath)
		}
	})

	for _, bundleName := range []string{"Evil.app", "UpperEvil.APP", "Automator.workflow", "Quick.action"} {
		t.Run("bundle_"+bundleName, func(t *testing.T) {
			bundleDir := filepath.Join(dir, bundleName)
			if err := os.Mkdir(bundleDir, 0o755); err != nil {
				t.Fatalf("Mkdir(%q): %v", bundleDir, err)
			}
			if gotPath, err := ValidateFolder(bundleDir); err == nil {
				t.Fatalf("ValidateFolder(%q) = %q, expected bundle error", bundleDir, gotPath)
			}
		})
	}

	t.Run("symlinks", func(t *testing.T) {
		targetDir := filepath.Join(dir, "real-target")
		if err := os.Mkdir(targetDir, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		linkDir := filepath.Join(dir, "link-target")
		if err := os.Symlink(targetDir, linkDir); err != nil {
			t.Skipf("symlinks unavailable in this environment: %v", err)
		}

		gotLink, err := ValidateFolder(linkDir)
		if err != nil {
			t.Fatalf("ValidateFolder(%q) unexpected error: %v", linkDir, err)
		}
		resolvedTarget, err := filepath.EvalSymlinks(targetDir)
		if err != nil {
			t.Fatalf("EvalSymlinks(%q): %v", targetDir, err)
		}
		if gotLink != filepath.Clean(resolvedTarget) {
			t.Fatalf("ValidateFolder(%q) = %q, want resolved target path %q", linkDir, gotLink, filepath.Clean(resolvedTarget))
		}

		appTarget := filepath.Join(dir, "Target.app")
		if err := os.Mkdir(appTarget, 0o755); err != nil {
			t.Fatalf("Mkdir: %v", err)
		}
		linkToApp := filepath.Join(dir, "innocent-name")
		if err := os.Symlink(appTarget, linkToApp); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		if gotApp, err := ValidateFolder(linkToApp); err == nil {
			t.Fatalf("ValidateFolder(%q) = %q, expected error for symlink to .app bundle", linkToApp, gotApp)
		}
	})
}

func TestHasControlChars(t *testing.T) {
	if hasControlChars("http://localhost:3000/café-日本語") {
		t.Fatal("expected valid UTF-8 text without control chars to pass")
	}
	if hasControlChars("\u00a0") {
		t.Fatal("did not expect NBSP U+00A0 to be treated as control char")
	}
	for _, s := range []string{"\x00", "\x1f", "\n", "\r", "\t", "\x7f", "\u0080", "\u0085", "\u009f", "\xff", "\xc3\x28"} {
		if !hasControlChars(s) {
			t.Errorf("hasControlChars(%q) = false, want true", s)
		}
	}
}

func TestNormalizeHostAndExecutableBundle(t *testing.T) {
	if got := normalizeHost("evil.example.com"); got != "" {
		t.Errorf("normalizeHost(evil.example.com) = %q, want empty", got)
	}
	if got := normalizeHost("internal.corp"); got != "" {
		t.Errorf("normalizeHost(internal.corp) = %q, want empty", got)
	}
	if got := normalizeHost("::ffff:0.0.0.0"); got != "localhost" {
		t.Errorf("normalizeHost(::ffff:0.0.0.0) = %q, want localhost", got)
	}

	bundlePaths := []string{
		"/Applications/Evil.app/Contents",
		"/Applications/Evil.app/Contents/Resources",
		"/tmp/installer.pkg",
		"/tmp/script.scptd",
		"/tmp/launch.command",
		"/tmp/plugin.bundle",
	}
	for _, p := range bundlePaths {
		if !isExecutableBundle(p) {
			t.Errorf("isExecutableBundle(%q) = false, want true", p)
		}
	}
	if isExecutableBundle("/Users/dev/my-app/src") {
		t.Error("isExecutableBundle(/Users/dev/my-app/src) = true, want false")
	}
}
