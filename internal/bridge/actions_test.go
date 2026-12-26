// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package bridge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/maksym-t-dev/port-kill/internal/buildinfo"
	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/testutil"
)

func TestNew_DefaultsOpenHooks(t *testing.T) {
	b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{})
	if b.hooks.OpenURL == nil {
		t.Fatalf("expected New to default hooks.OpenURL when nil")
	}
	if b.hooks.OpenFolder == nil {
		t.Fatalf("expected New to default hooks.OpenFolder when nil")
	}
}

func TestToPortItem_ContainerMetadataAndLocalURL(t *testing.T) {
	tests := []struct {
		name        string
		entry       ports.PortEntry
		wantURL     string
		wantContain bool
	}{
		{
			name: "listening TCP with container metadata",
			entry: ports.PortEntry{
				Port:           8080,
				Protocol:       ports.ProtoTCP,
				Family:         "IPv4",
				LocalAddr:      "0.0.0.0",
				Status:         "LISTEN",
				PID:            testutil.SafePID(101),
				ProcessName:    "com.docker.backend.exe",
				ContainerID:    "a1b2c3d4e5f6",
				ContainerName:  "web-api",
				ContainerImage: "nginx:alpine",
				ContainerHost:  true,
			},
			wantURL:     "http://localhost:8080",
			wantContain: true,
		},
		{
			name: "listening TCP HTTPS flag builds https URL",
			entry: ports.PortEntry{
				Port:        3443,
				Protocol:    ports.ProtoTCP,
				Family:      "IPv4",
				LocalAddr:   "127.0.0.1",
				Status:      "LISTEN",
				PID:         testutil.SafePID(102),
				ProcessName: "node.exe",
				Cmdline:     "node server.js --https",
			},
			wantURL: "https://localhost:3443",
		},
		{
			name: "listening UDP must not generate LocalURL",
			entry: ports.PortEntry{
				Port:        5353,
				Protocol:    ports.ProtoUDP,
				Family:      "IPv4",
				LocalAddr:   "0.0.0.0",
				Status:      "NONE",
				PID:         testutil.SafePID(103),
				ProcessName: "mdns.exe",
			},
			wantURL: "",
		},
		{
			name: "established TCP must not generate LocalURL",
			entry: ports.PortEntry{
				Port:        443,
				Protocol:    ports.ProtoTCP,
				Family:      "IPv4",
				LocalAddr:   "192.168.1.50",
				RemoteAddr:  "93.184.216.34:443",
				Status:      "ESTABLISHED",
				PID:         testutil.SafePID(104),
				ProcessName: "curl.exe",
			},
			wantURL: "",
		},
		{
			name: "invalid TCP port leaves LocalURL empty",
			entry: ports.PortEntry{
				Port:        0,
				Protocol:    ports.ProtoTCP,
				Family:      "IPv4",
				LocalAddr:   "127.0.0.1",
				Status:      "LISTEN",
				PID:         testutil.SafePID(105),
				ProcessName: "weird.exe",
			},
			wantURL: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			item := toPortItem(tc.entry, false)
			if item.LocalURL != tc.wantURL {
				t.Fatalf("LocalURL = %q, want %q", item.LocalURL, tc.wantURL)
			}
			if item.ContainerID != tc.entry.ContainerID ||
				item.ContainerName != tc.entry.ContainerName ||
				item.ContainerImage != tc.entry.ContainerImage ||
				item.ContainerHost != tc.entry.ContainerHost {
				t.Fatalf("container metadata mismatch: got id=%q name=%q image=%q host=%v",
					item.ContainerID, item.ContainerName, item.ContainerImage, item.ContainerHost)
			}

			raw, err := json.Marshal(item)
			if err != nil {
				t.Fatalf("json.Marshal(PortItem): %v", err)
			}
			var m map[string]any
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("json.Unmarshal: %v", err)
			}

			if tc.wantContain {
				for _, k := range []string{"container_id", "container_name", "container_image", "container_host", "local_url"} {
					if _, ok := m[k]; !ok {
						t.Fatalf("expected JSON key %q to be present, JSON=%s", k, raw)
					}
				}
			} else if tc.wantURL == "" {
				for _, k := range []string{"container_id", "container_name", "container_image", "container_host", "local_url"} {
					if _, ok := m[k]; ok {
						t.Fatalf("expected empty omitempty JSON key %q to be omitted, JSON=%s", k, raw)
					}
				}
			}
		})
	}
}

func TestListPorts_EnrichesContainerFieldsAndLocalURL(t *testing.T) {
	tcpPID := testutil.SafePID(111)
	udpPID := testutil.SafePID(112)
	estPID := testutil.SafePID(113)

	entries := []ports.PortEntry{
		{
			Port:           3000,
			Protocol:       ports.ProtoTCP,
			Family:         "IPv4",
			LocalAddr:      "127.0.0.1",
			Status:         "LISTEN",
			PID:            tcpPID,
			ProcessName:    "docker-proxy",
			Category:       ports.CategoryContainer,
			ContainerID:    "deadbeef1234",
			ContainerName:  "frontend",
			ContainerImage: "node:22-alpine",
			ContainerHost:  true,
		},
		{
			Port:        5353,
			Protocol:    ports.ProtoUDP,
			Family:      "IPv4",
			LocalAddr:   "0.0.0.0",
			Status:      "NONE",
			PID:         udpPID,
			ProcessName: "dev-dns.exe",
			Category:    ports.CategoryOther,
		},
		{
			Port:        51234,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "192.168.1.20",
			RemoteAddr:  "1.1.1.1:443",
			Status:      "ESTABLISHED",
			PID:         estPID,
			ProcessName: "curl.exe",
			Category:    ports.CategoryOther,
		},
	}

	b := New(&mockScanner{entries: entries}, &mockKiller{}, config.Default(), HostHooks{})

	devResp, err := b.ListPorts("dev")
	if err != nil {
		t.Fatalf("ListPorts(dev) failed: %v", err)
	}
	if len(devResp.Items) != 2 {
		t.Fatalf("expected 2 items in dev tab, got %d", len(devResp.Items))
	}

	var foundTCP, foundUDP bool
	for _, item := range devResp.Items {
		switch item.PID {
		case tcpPID:
			foundTCP = true
			if item.ContainerID != "deadbeef1234" ||
				item.ContainerName != "frontend" ||
				item.ContainerImage != "node:22-alpine" ||
				!item.ContainerHost {
				t.Fatalf("container fields not propagated in ListPorts: %+v", item)
			}
			if item.LocalURL != "http://localhost:3000" {
				t.Fatalf("expected LocalURL http://localhost:3000, got %q", item.LocalURL)
			}
		case udpPID:
			foundUDP = true
			if item.LocalURL != "" {
				t.Fatalf("expected empty LocalURL for UDP socket, got %q", item.LocalURL)
			}
		}
	}
	if !foundTCP || !foundUDP {
		t.Fatalf("missing expected items in dev tab: foundTCP=%v foundUDP=%v", foundTCP, foundUDP)
	}

	advResp, err := b.ListPorts("advanced")
	if err != nil {
		t.Fatalf("ListPorts(advanced) failed: %v", err)
	}
	var foundEst bool
	for _, item := range advResp.Items {
		if item.PID == estPID {
			foundEst = true
			if item.LocalURL != "" {
				t.Fatalf("expected empty LocalURL for ESTABLISHED TCP socket, got %q", item.LocalURL)
			}
		}
	}
	if !foundEst {
		t.Fatalf("expected ESTABLISHED TCP entry in advanced tab")
	}
}

func TestToPortItem_MasksSecretsAndSanitizesDisplayFields(t *testing.T) {
	entry := ports.PortEntry{
		Port:           3443,
		Protocol:       ports.ProtoTCP,
		Family:         "IPv4",
		LocalAddr:      "127.0.0.1",
		Status:         "LISTEN",
		PID:            testutil.SafePID(121),
		ParentName:     "bash\x1b[31m\r\n",
		ProcessName:    "node\x1b[2J\x1b[31m.exe\x07",
		Cmdline:        "node server.js --https --token=supersecret123 --database-url postgres://admin:dbpass99@127.0.0.1:5432/app \x1b[32m--port=3443\x1b[0m",
		Exe:            "C:\\app\\node\x1b[31m.exe",
		Cwd:            "C:\\app\u202Edir\u202C",
		Tag:            "Vite\x1b]0;EvilTitle\x07 Dev",
		ContainerName:  "\x1b[33mweb-api\x1b[0m",
		ContainerImage: "nginx:\x1b[31malpine\x1b[0m",
		SystemReason:   "System\tReason\x00",
	}

	item := toPortItem(entry, true)

	if item.LocalURL != "https://localhost:3443" {
		t.Fatalf("expected https LocalURL preserved before secret masking, got %q", item.LocalURL)
	}
	if strings.Contains(item.Cmdline, "supersecret123") || strings.Contains(item.Cmdline, "dbpass99") {
		t.Fatalf("expected secrets masked in Cmdline, got %q", item.Cmdline)
	}
	if !strings.Contains(item.Cmdline, "--token=***") {
		t.Fatalf("expected --token=*** in Cmdline, got %q", item.Cmdline)
	}
	if !strings.Contains(item.Cmdline, "postgres://admin:***@127.0.0.1:5432/app") {
		t.Fatalf("expected DB password masked in Cmdline, got %q", item.Cmdline)
	}
	if strings.Contains(item.Cmdline, "\x1b") {
		t.Fatalf("expected ANSI stripped from Cmdline, got %q", item.Cmdline)
	}

	if item.ProcessName != "node.exe" {
		t.Fatalf("ProcessName = %q, want %q", item.ProcessName, "node.exe")
	}
	if item.ParentName != "bash  " {
		t.Fatalf("ParentName = %q, want %q", item.ParentName, "bash  ")
	}
	if item.Exe != "C:\\app\\node.exe" {
		t.Fatalf("Exe = %q, want %q", item.Exe, "C:\\app\\node.exe")
	}
	if item.Cwd != "C:\\appdir" {
		t.Fatalf("Cwd = %q, want %q", item.Cwd, "C:\\appdir")
	}
	if item.Tag != "Vite Dev" {
		t.Fatalf("Tag = %q, want %q", item.Tag, "Vite Dev")
	}
	if item.ContainerName != "web-api" {
		t.Fatalf("ContainerName = %q, want %q", item.ContainerName, "web-api")
	}
	if item.ContainerImage != "nginx:alpine" {
		t.Fatalf("ContainerImage = %q, want %q", item.ContainerImage, "nginx:alpine")
	}
	if item.SystemReason != "System Reason" {
		t.Fatalf("SystemReason = %q, want %q", item.SystemReason, "System Reason")
	}
}

func TestOpenURL_ValidationSuccessAndHookError(t *testing.T) {
	seedPort3000 := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         testutil.SafePID(131),
			ProcessName: "node.exe",
		},
	}

	t.Run("blocks dangerous or invalid URLs without calling hook", func(t *testing.T) {
		blockedInputs := []struct {
			name string
			url  string
		}{
			{name: "file scheme windows", url: "file:///C:/Windows/System32/calc.exe"},
			{name: "file scheme unix", url: "file:///etc/passwd"},
			{name: "javascript scheme", url: "javascript:alert(1)"},
			{name: "empty string", url: ""},
			{name: "whitespace only", url: "   \t  "},
			{name: "CRLF injection", url: "http://localhost:3000/\r\nX-Test: 1"},
			{name: "LF control char", url: "http://localhost:3000/\nfoo"},
		}

		for _, tc := range blockedInputs {
			t.Run(tc.name, func(t *testing.T) {
				hookCalls := 0
				b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
					OpenURL: func(string) error {
						hookCalls++
						return nil
					},
				})

				resp, err := b.OpenURL(tc.url)
				if err != nil {
					t.Fatalf("OpenURL(%q) returned unexpected Go error: %v", tc.url, err)
				}
				if resp.Success {
					t.Fatalf("OpenURL(%q) should fail, got %+v", tc.url, resp)
				}
				if resp.Error == "" {
					t.Fatalf("OpenURL(%q) expected non-empty Error, got %+v", tc.url, resp)
				}
				if resp.Message != "" {
					t.Fatalf("OpenURL(%q) expected empty Message on error, got %q", tc.url, resp.Message)
				}
				if hookCalls != 0 {
					t.Fatalf("OpenURL(%q) called hook %d times, want 0", tc.url, hookCalls)
				}
			})
		}
	})

	t.Run("opens valid HTTP URL and normalizes scheme", func(t *testing.T) {
		var gotURLs []string
		b := New(&mockScanner{entries: seedPort3000}, &mockKiller{}, config.Default(), HostHooks{
			OpenURL: func(rawURL string) error {
				gotURLs = append(gotURLs, rawURL)
				return nil
			},
		})
		if _, err := b.ListPorts("dev"); err != nil {
			t.Fatalf("ListPorts failed: %v", err)
		}

		resp, err := b.OpenURL("http://localhost:3000")
		if err != nil {
			t.Fatalf("OpenURL unexpected Go error: %v", err)
		}
		if !resp.Success || resp.Error != "" || resp.Message != "Opened http://localhost:3000" {
			t.Fatalf("unexpected ActionResponse: %+v", resp)
		}
		if len(gotURLs) != 1 || gotURLs[0] != "http://localhost:3000" {
			t.Fatalf("unexpected hook invocations: %#v", gotURLs)
		}

		respUpper, err := b.OpenURL("  HTTP://localhost:3000  ")
		if err != nil {
			t.Fatalf("OpenURL(trimmed uppercase) unexpected Go error: %v", err)
		}
		if !respUpper.Success || respUpper.Message != "Opened http://localhost:3000" {
			t.Fatalf("unexpected trimmed ActionResponse: %+v", respUpper)
		}
		if len(gotURLs) != 2 || gotURLs[1] != "http://localhost:3000" {
			t.Fatalf("expected normalized URL passed to hook, got %#v", gotURLs)
		}
	})

	t.Run("propagates hook failure in ActionResponse", func(t *testing.T) {
		b := New(&mockScanner{entries: seedPort3000}, &mockKiller{}, config.Default(), HostHooks{
			OpenURL: func(string) error {
				return errors.New("browser launch failed")
			},
		})
		if _, err := b.ListPorts("dev"); err != nil {
			t.Fatalf("ListPorts failed: %v", err)
		}

		resp, err := b.OpenURL("http://localhost:3000")
		if err != nil {
			t.Fatalf("OpenURL should return nil Go error on hook failure, got %v", err)
		}
		if resp.Success || resp.Error != "browser launch failed" || resp.Message != "" {
			t.Fatalf("unexpected hook error ActionResponse: %+v", resp)
		}
	})
}

func TestOpenURL_AllowlistEnforcement(t *testing.T) {
	multiPortPID := testutil.SafePID(141)
	sysWebPID := testutil.SafePID(142)

	var opened []string
	scanner := &mockScanner{
		entries: []ports.PortEntry{
			{
				Port:        3000,
				Protocol:    ports.ProtoTCP,
				Family:      "IPv4",
				LocalAddr:   "127.0.0.1",
				Status:      "LISTEN",
				PID:         multiPortPID,
				ProcessName: "node.exe",
			},
			{
				Port:        3443,
				Protocol:    ports.ProtoTCP,
				Family:      "IPv4",
				LocalAddr:   "127.0.0.1",
				Status:      "LISTEN",
				PID:         multiPortPID, // same PID listening on two ports
				ProcessName: "node.exe",
				Cmdline:     "node server.js --https",
			},
			{
				Port:        8080,
				Protocol:    ports.ProtoTCP,
				Family:      "IPv4",
				LocalAddr:   "0.0.0.0",
				Status:      "LISTEN",
				PID:         sysWebPID,
				ProcessName: "sys-web.exe",
				IsSystem:    true,
			},
		},
	}

	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{
		OpenURL: func(rawURL string) error {
			opened = append(opened, rawURL)
			return nil
		},
	})

	// buildinfo.SourceURL must be allowed even before any ListPorts call.
	srcResp, err := b.OpenURL("  HTTPS://github.com/maksym-t-dev/port-kill  ")
	if err != nil {
		t.Fatalf("OpenURL(SourceURL) error: %v", err)
	}
	if !srcResp.Success || srcResp.Message != "Opened "+buildinfo.SourceURL {
		t.Fatalf("expected SourceURL allowed, got %+v", srcResp)
	}

	// Non-allowlisted URL must be rejected before ListPorts.
	preResp, err := b.OpenURL("http://localhost:3000")
	if err != nil {
		t.Fatalf("OpenURL(unscanned) error: %v", err)
	}
	if preResp.Success || preResp.Error != "URL is not in the active PortKill allowlist" {
		t.Fatalf("expected allowlist rejection before scan, got %+v", preResp)
	}

	// Scan dev tab: must populate allowedURLs for BOTH ports of multiPortPID,
	// while excluding hidden system listening port 8080.
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts(dev) failed: %v", err)
	}

	for _, allowed := range []string{"http://localhost:3000", "https://localhost:3443", buildinfo.SourceURL} {
		resp, err := b.OpenURL(allowed)
		if err != nil {
			t.Fatalf("OpenURL(%q) error: %v", allowed, err)
		}
		if !resp.Success {
			t.Fatalf("expected %q to be allowlisted, got %+v", allowed, resp)
		}
	}

	for _, blocked := range []string{"http://localhost:8080", "http://localhost:9999", "https://example.com", buildinfo.SourceURL + "/issues"} {
		resp, err := b.OpenURL(blocked)
		if err != nil {
			t.Fatalf("OpenURL(%q) error: %v", blocked, err)
		}
		if resp.Success || resp.Error != "URL is not in the active PortKill allowlist" {
			t.Fatalf("expected %q rejected by allowlist, got %+v", blocked, resp)
		}
	}

	// Scan advanced tab: hidden system listening port 8080 becomes visible and allowlisted.
	if _, err := b.ListPorts("advanced"); err != nil {
		t.Fatalf("ListPorts(advanced) failed: %v", err)
	}
	sysResp, err := b.OpenURL("http://localhost:8080")
	if err != nil {
		t.Fatalf("OpenURL(http://localhost:8080) after advanced scan error: %v", err)
	}
	if !sysResp.Success {
		t.Fatalf("expected http://localhost:8080 allowlisted after advanced scan, got %+v", sysResp)
	}

	// Rescan dropping port 3000 must revoke http://localhost:3000 from allowlist.
	scanner.entries = scanner.entries[1:2]
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("second ListPorts failed: %v", err)
	}
	staleResp, err := b.OpenURL("http://localhost:3000")
	if err != nil {
		t.Fatalf("OpenURL(stale) error: %v", err)
	}
	if staleResp.Success || staleResp.Error != "URL is not in the active PortKill allowlist" {
		t.Fatalf("expected stale URL rejected after rescan, got %+v", staleResp)
	}

	// Only the 5 allowed calls (1 pre-scan SourceURL + 3 dev + 1 advanced) should reach the hook.
	if len(opened) != 5 {
		t.Fatalf("expected 5 hook calls, got %d: %#v", len(opened), opened)
	}
}

func TestOpenFolder_ValidationSuccessAndHookError(t *testing.T) {
	t.Run("blocks empty, file, missing, and control-char paths without calling hook", func(t *testing.T) {
		tmp := t.TempDir()
		filePath := filepath.Join(tmp, "sample.txt")
		if err := os.WriteFile(filePath, []byte("hello"), 0o644); err != nil {
			t.Fatalf("write temp file: %v", err)
		}
		missingPath := filepath.Join(tmp, "does-not-exist")

		blockedInputs := []struct {
			name string
			dir  string
		}{
			{name: "empty path", dir: ""},
			{name: "whitespace path", dir: "   "},
			{name: "file instead of directory", dir: filePath},
			{name: "non-existent directory", dir: missingPath},
			{name: "CRLF control char", dir: tmp + "\r\n"},
		}

		for _, tc := range blockedInputs {
			t.Run(tc.name, func(t *testing.T) {
				hookCalls := 0
				b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
					OpenFolder: func(string) error {
						hookCalls++
						return nil
					},
				})

				resp, err := b.OpenFolder(tc.dir)
				if err != nil {
					t.Fatalf("OpenFolder(%q) returned unexpected Go error: %v", tc.dir, err)
				}
				if resp.Success {
					t.Fatalf("OpenFolder(%q) should fail, got %+v", tc.dir, resp)
				}
				if resp.Error == "" {
					t.Fatalf("OpenFolder(%q) expected non-empty Error, got %+v", tc.dir, resp)
				}
				if resp.Message != "" {
					t.Fatalf("OpenFolder(%q) expected empty Message on error, got %q", tc.dir, resp.Message)
				}
				if hookCalls != 0 {
					t.Fatalf("OpenFolder(%q) called hook %d times, want 0", tc.dir, hookCalls)
				}
			})
		}
	})

	t.Run("opens valid directory and passes cleaned path", func(t *testing.T) {
		tmp := t.TempDir()
		resolvedTmp := filepath.Clean(tmp)
		if r, err := filepath.EvalSymlinks(tmp); err == nil {
			resolvedTmp = filepath.Clean(r)
		}

		var gotDirs []string
		scanner := &mockScanner{
			entries: []ports.PortEntry{
				{
					Port:        3000,
					Protocol:    ports.ProtoTCP,
					Status:      "LISTEN",
					PID:         testutil.SafePID(151),
					ProcessName: "node.exe",
					Cwd:         tmp,
				},
			},
		}
		b := New(scanner, &mockKiller{}, config.Default(), HostHooks{
			OpenFolder: func(dir string) error {
				gotDirs = append(gotDirs, dir)
				return nil
			},
		})
		if _, err := b.ListPorts("dev"); err != nil {
			t.Fatalf("ListPorts failed: %v", err)
		}

		resp, err := b.OpenFolder("  " + tmp + string(os.PathSeparator) + ".  ")
		if err != nil {
			t.Fatalf("OpenFolder unexpected Go error: %v", err)
		}
		if !resp.Success || resp.Error != "" || resp.Message != "Opened "+resolvedTmp {
			t.Fatalf("unexpected ActionResponse: %+v", resp)
		}
		if len(gotDirs) != 1 || gotDirs[0] != resolvedTmp {
			t.Fatalf("expected cleaned resolved path %q passed to hook, got %#v", resolvedTmp, gotDirs)
		}
	})

	t.Run("propagates hook failure in ActionResponse", func(t *testing.T) {
		tmp := t.TempDir()
		scanner := &mockScanner{
			entries: []ports.PortEntry{
				{
					Port:        3000,
					Protocol:    ports.ProtoTCP,
					Status:      "LISTEN",
					PID:         testutil.SafePID(152),
					ProcessName: "node.exe",
					Cwd:         tmp,
				},
			},
		}
		b := New(scanner, &mockKiller{}, config.Default(), HostHooks{
			OpenFolder: func(string) error {
				return errors.New("file manager launch failed")
			},
		})
		if _, err := b.ListPorts("dev"); err != nil {
			t.Fatalf("ListPorts failed: %v", err)
		}

		resp, err := b.OpenFolder(tmp)
		if err != nil {
			t.Fatalf("OpenFolder should return nil Go error on hook failure, got %v", err)
		}
		if resp.Success || resp.Error != "file manager launch failed" || resp.Message != "" {
			t.Fatalf("unexpected hook error ActionResponse: %+v", resp)
		}
	})
}

func TestOpenFolder_AllowlistEnforcement(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()
	dirOutside := t.TempDir()

	var opened []string
	scanner := &mockScanner{
		entries: []ports.PortEntry{
			{
				Port:        3000,
				Protocol:    ports.ProtoTCP,
				Status:      "LISTEN",
				PID:         testutil.SafePID(161),
				ProcessName: "node.exe",
				Cwd:         dirA + string(os.PathSeparator) + ".",
			},
			{
				Port:        443,
				Protocol:    ports.ProtoTCP,
				Status:      "ESTABLISHED",
				PID:         testutil.SafePID(162),
				ProcessName: "worker.exe",
				Cwd:         dirB,
			},
		},
	}

	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{
		OpenFolder: func(dir string) error {
			opened = append(opened, dir)
			return nil
		},
	})

	// Before ListPorts, even an existing directory must be rejected.
	preResp, err := b.OpenFolder(dirA)
	if err != nil {
		t.Fatalf("OpenFolder(pre-scan) error: %v", err)
	}
	if preResp.Success || preResp.Error != "Folder is not in the active PortKill allowlist" {
		t.Fatalf("expected allowlist error before scan, got %+v", preResp)
	}

	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts(dev) failed: %v", err)
	}

	// Visible dirA (cleaned) must be allowed; hidden ESTABLISHED entry dirB must be rejected on dev tab.
	respA, err := b.OpenFolder(dirA)
	if err != nil {
		t.Fatalf("OpenFolder(%q) error: %v", dirA, err)
	}
	if !respA.Success {
		t.Fatalf("expected %q to be allowlisted after dev scan, got %+v", dirA, respA)
	}
	respBDev, err := b.OpenFolder(dirB)
	if err != nil {
		t.Fatalf("OpenFolder(%q) dev error: %v", dirB, err)
	}
	if respBDev.Success || respBDev.Error != "Folder is not in the active PortKill allowlist" {
		t.Fatalf("expected hidden ESTABLISHED Cwd %q rejected after dev scan, got %+v", dirB, respBDev)
	}

	// Scan advanced tab: hidden ESTABLISHED entry dirB becomes allowlisted.
	if _, err := b.ListPorts("advanced"); err != nil {
		t.Fatalf("ListPorts(advanced) failed: %v", err)
	}
	respBAdv, err := b.OpenFolder(dirB)
	if err != nil {
		t.Fatalf("OpenFolder(%q) advanced error: %v", dirB, err)
	}
	if !respBAdv.Success {
		t.Fatalf("expected %q to be allowlisted after advanced scan, got %+v", dirB, respBAdv)
	}

	// Existing directory not in any scanned entry's Cwd must be rejected.
	outResp, err := b.OpenFolder(dirOutside)
	if err != nil {
		t.Fatalf("OpenFolder(outside) error: %v", err)
	}
	if outResp.Success || outResp.Error != "Folder is not in the active PortKill allowlist" {
		t.Fatalf("expected outside directory rejected, got %+v", outResp)
	}

	// Rescan dropping dirA must revoke it from allowlist.
	scanner.entries = scanner.entries[1:]
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("second ListPorts failed: %v", err)
	}
	staleResp, err := b.OpenFolder(dirA)
	if err != nil {
		t.Fatalf("OpenFolder(stale) error: %v", err)
	}
	if staleResp.Success || staleResp.Error != "Folder is not in the active PortKill allowlist" {
		t.Fatalf("expected stale folder rejected after rescan, got %+v", staleResp)
	}

	if len(opened) != 2 {
		t.Fatalf("expected 2 hook calls, got %d: %#v", len(opened), opened)
	}
}
