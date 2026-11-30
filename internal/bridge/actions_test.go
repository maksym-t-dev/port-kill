package bridge

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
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
				PID:            4001,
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
				PID:         4002,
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
				PID:         4003,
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
				PID:         4004,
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
				PID:         4005,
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
	entries := []ports.PortEntry{
		{
			Port:           3000,
			Protocol:       ports.ProtoTCP,
			Family:         "IPv4",
			LocalAddr:      "127.0.0.1",
			Status:         "LISTEN",
			PID:            1001,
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
			PID:         1002,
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
			PID:         1003,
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
		case 1001:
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
		case 1002:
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
		if item.PID == 1003 {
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

func TestOpenURL_ValidationSuccessAndHookError(t *testing.T) {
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
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			OpenURL: func(rawURL string) error {
				gotURLs = append(gotURLs, rawURL)
				return nil
			},
		})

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
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			OpenURL: func(string) error {
				return errors.New("browser launch failed")
			},
		})

		resp, err := b.OpenURL("http://localhost:3000")
		if err != nil {
			t.Fatalf("OpenURL should return nil Go error on hook failure, got %v", err)
		}
		if resp.Success || resp.Error != "browser launch failed" || resp.Message != "" {
			t.Fatalf("unexpected hook error ActionResponse: %+v", resp)
		}
	})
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
		cleanTmp := filepath.Clean(tmp)

		var gotDirs []string
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			OpenFolder: func(dir string) error {
				gotDirs = append(gotDirs, dir)
				return nil
			},
		})

		resp, err := b.OpenFolder("  " + tmp + string(os.PathSeparator) + ".  ")
		if err != nil {
			t.Fatalf("OpenFolder unexpected Go error: %v", err)
		}
		if !resp.Success || resp.Error != "" || resp.Message != "Opened "+cleanTmp {
			t.Fatalf("unexpected ActionResponse: %+v", resp)
		}
		if len(gotDirs) != 1 || gotDirs[0] != cleanTmp {
			t.Fatalf("expected cleaned path %q passed to hook, got %#v", cleanTmp, gotDirs)
		}
	})

	t.Run("propagates hook failure in ActionResponse", func(t *testing.T) {
		tmp := t.TempDir()
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			OpenFolder: func(string) error {
				return errors.New("file manager launch failed")
			},
		})

		resp, err := b.OpenFolder(tmp)
		if err != nil {
			t.Fatalf("OpenFolder should return nil Go error on hook failure, got %v", err)
		}
		if resp.Success || resp.Error != "file manager launch failed" || resp.Message != "" {
			t.Fatalf("unexpected hook error ActionResponse: %+v", resp)
		}
	})
}
