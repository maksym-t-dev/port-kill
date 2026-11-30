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
		"https://localhost:8443/app",
		"HTTP://127.0.0.1:8080",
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
		"http://localhost:99999",
	}
	for _, raw := range invalidCases {
		if got, err := ValidateHTTPURL(raw); err == nil {
			t.Errorf("ValidateHTTPURL(%q) = %q, expected error", raw, got)
		}
	}
}

func TestValidateFolder(t *testing.T) {
	dir := t.TempDir()
	got, err := ValidateFolder(dir)
	if err != nil {
		t.Fatalf("ValidateFolder(%q) unexpected error: %v", dir, err)
	}
	if got != filepath.Clean(dir) {
		t.Fatalf("ValidateFolder() = %q, want %q", got, filepath.Clean(dir))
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

	if _, err := ValidateFolder(""); err == nil {
		t.Fatal("expected error for empty folder path")
	}

	if _, err := ValidateFolder(dir + "\n"); err == nil {
		t.Fatal("expected error for folder path with newline")
	}
}
