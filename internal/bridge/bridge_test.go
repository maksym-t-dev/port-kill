package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"portkill/internal/config"
	"portkill/internal/ports"
	"portkill/internal/process"
)

type mockScanner struct {
	entries  []ports.PortEntry
	err      error
	lastOpts ports.ScanOptions
}

func (m *mockScanner) Scan(_ context.Context, opts ports.ScanOptions) ([]ports.PortEntry, error) {
	m.lastOpts = opts
	if m.err != nil {
		return nil, m.err
	}
	out := make([]ports.PortEntry, len(m.entries))
	copy(out, m.entries)
	return out, nil
}

type killCall struct {
	pid  int32
	mode process.KillMode
}

type mockKiller struct {
	calls  []killCall
	result process.KillResult
}

func (m *mockKiller) Kill(_ context.Context, pid int32, mode process.KillMode) process.KillResult {
	m.calls = append(m.calls, killCall{pid: pid, mode: mode})
	res := m.result
	res.PID = pid
	if res.KilledCount == 0 && res.Err == nil {
		res.KilledCount = 1
	}
	return res
}

func sampleEntries() []ports.PortEntry {
	return []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         1001,
			PPID:        500,
			ParentName:  "powershell.exe",
			ProcessName: "node.exe",
			Cmdline:     "node server.js",
			MemoryRSS:   52 * 1024 * 1024,
			Uptime:      2*time.Hour + 5*time.Minute,
			Tag:         "Node / Next.js",
			Category:    ports.CategoryRuntime,
			IsSystem:    false,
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
			IsSystem:    false,
		},
		{
			Port:        443,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "192.168.1.10",
			RemoteAddr:  "93.184.216.34:443",
			Status:      "ESTABLISHED",
			PID:         1003,
			ProcessName: "curl.exe",
			Category:    ports.CategoryOther,
			IsSystem:    false,
		},
		{
			Port:         135,
			Protocol:     ports.ProtoTCP,
			Family:       "IPv4",
			LocalAddr:    "0.0.0.0",
			Status:       "LISTEN",
			PID:          880,
			ProcessName:  "svchost.exe",
			Category:     ports.CategorySystem,
			IsSystem:     true,
			SystemReason: "Windows Service Host",
		},
	}
}

func TestListPorts_DevTabFiltersSystemAndNonListening(t *testing.T) {
	scanner := &mockScanner{entries: sampleEntries()}
	var gotDevCount int
	devHookCalled := false

	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{
		OnDevCountChanged: func(devCount int) {
			devHookCalled = true
			gotDevCount = devCount
		},
	})

	resp, err := b.ListPorts("dev")
	if err != nil {
		t.Fatalf("ListPorts(dev) unexpected error: %v", err)
	}
	if scanner.lastOpts.IncludeAll {
		t.Fatalf("expected IncludeAll=false for dev tab")
	}
	if resp.DevCount != 2 {
		t.Fatalf("expected DevCount=2, got %d", resp.DevCount)
	}
	if resp.TotalCount != 4 {
		t.Fatalf("expected TotalCount=4, got %d", resp.TotalCount)
	}
	if !devHookCalled || gotDevCount != 2 {
		t.Fatalf("expected OnDevCountChanged(2), called=%v got=%d", devHookCalled, gotDevCount)
	}
	if len(resp.Items) != 2 {
		t.Fatalf("expected 2 items in dev tab, got %d", len(resp.Items))
	}

	first := resp.Items[0]
	if first.Port != 3000 || !first.IsFavorite || first.ReadOnly {
		t.Fatalf("unexpected first item metadata: %+v", first)
	}
	if first.MemoryFormatted != "52 MB" {
		t.Fatalf("expected MemoryFormatted '52 MB', got %q", first.MemoryFormatted)
	}
	if first.UptimeFormatted != "2h 5m" || first.UptimeSeconds != 7500 {
		t.Fatalf("unexpected uptime formatting: %q (%ds)", first.UptimeFormatted, first.UptimeSeconds)
	}
}

func TestListPorts_AdvancedTabIncludesSystemReadOnly(t *testing.T) {
	scanner := &mockScanner{entries: sampleEntries()}
	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{})

	resp, err := b.ListPorts("advanced")
	if err != nil {
		t.Fatalf("ListPorts(advanced) unexpected error: %v", err)
	}
	if !scanner.lastOpts.IncludeAll {
		t.Fatalf("expected IncludeAll=true for advanced tab")
	}
	if len(resp.Items) != 4 {
		t.Fatalf("expected 4 items in advanced tab, got %d", len(resp.Items))
	}
	if resp.DevCount != 2 || resp.TotalCount != 4 {
		t.Fatalf("unexpected counts: dev=%d total=%d", resp.DevCount, resp.TotalCount)
	}

	var foundSystem bool
	for _, item := range resp.Items {
		if item.PID == 880 {
			foundSystem = true
			if !item.IsSystem || !item.ReadOnly {
				t.Fatalf("expected system entry to have IsSystem=true and ReadOnly=true: %+v", item)
			}
			if item.SystemReason != "Windows Service Host" {
				t.Fatalf("expected SystemReason preserved, got %q", item.SystemReason)
			}
		}
	}
	if !foundSystem {
		t.Fatalf("expected system entry PID 880 in advanced tab")
	}
}

func TestListPorts_ScannerError(t *testing.T) {
	scanner := &mockScanner{err: errors.New("socket scan failed")}
	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{})

	resp, err := b.ListPorts("dev")
	if err == nil {
		t.Fatalf("expected error from ListPorts")
	}
	if resp.Error == "" {
		t.Fatalf("expected Error message in response")
	}
	if resp.Items == nil || len(resp.Items) != 0 {
		t.Fatalf("expected non-nil empty Items slice, got %#v", resp.Items)
	}
}

func TestKillPort_BlocksSystemProcesses(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        135,
			Protocol:    ports.ProtoTCP,
			Status:      "LISTEN",
			PID:         1200,
			ProcessName: "custom-protected.exe",
			IsSystem:    true,
		},
		{
			Port:        445,
			Protocol:    ports.ProtoTCP,
			Status:      "LISTEN",
			PID:         1300,
			ProcessName: "svchost.exe",
			// Intentionally false to prove AssessSafety still protects core OS processes.
			IsSystem: false,
		},
	}

	scanner := &mockScanner{entries: entries}
	killer := &mockKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})

	if _, err := b.ListPorts("advanced"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	protectedPIDs := []int32{
		1200,               // cached IsSystem=true
		1300,               // svchost.exe caught by AssessSafety
		4,                  // Windows kernel PID caught by AssessSafety
		0,                  // System Idle
		-5,                 // invalid PID
		int32(os.Getpid()), // self PID
	}

	for _, pid := range protectedPIDs {
		resp, err := b.KillPort(pid, false)
		if err != nil {
			t.Fatalf("KillPort(%d) returned unexpected error: %v", pid, err)
		}
		if resp.Success {
			t.Fatalf("KillPort(%d) must not succeed for protected PID", pid)
		}
		if resp.Error != protectedProcessError {
			t.Fatalf("KillPort(%d) error = %q, want %q", pid, resp.Error, protectedProcessError)
		}
	}

	if len(killer.calls) != 0 {
		t.Fatalf("killer.Kill must never be called for protected PIDs, got %d calls: %+v", len(killer.calls), killer.calls)
	}
}

func TestKillPort_KillsNormalProcessGracefulAndTree(t *testing.T) {
	scanner := &mockScanner{entries: sampleEntries()}
	killer := &mockKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})

	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	resp, err := b.KillPort(1001, false)
	if err != nil {
		t.Fatalf("KillPort graceful unexpected error: %v", err)
	}
	if !resp.Success || resp.PID != 1001 || resp.KilledCount != 1 {
		t.Fatalf("unexpected graceful kill response: %+v", resp)
	}

	killer.result = process.KillResult{KilledCount: 3}
	treeResp, err := b.KillPort(1001, true)
	if err != nil {
		t.Fatalf("KillPort tree unexpected error: %v", err)
	}
	if !treeResp.Success || treeResp.KilledCount != 3 {
		t.Fatalf("unexpected tree kill response: %+v", treeResp)
	}

	if len(killer.calls) != 2 {
		t.Fatalf("expected 2 kill calls, got %d", len(killer.calls))
	}
	if killer.calls[0].mode != process.ModeGraceful || killer.calls[1].mode != process.ModeTree {
		t.Fatalf("unexpected kill modes: %+v", killer.calls)
	}

	killer.result = process.KillResult{Err: errors.New("permission denied (Run as Administrator)")}
	failResp, err := b.KillPort(1001, false)
	if err != nil {
		t.Fatalf("KillPort error path unexpected err: %v", err)
	}
	if failResp.Success || failResp.Error == "" {
		t.Fatalf("expected failure KillResponse, got %+v", failResp)
	}
}

func TestSettings_GetAndSaveValidationAndHooks(t *testing.T) {
	var savedCfg config.Config
	var savedCalls int
	var appliedHotkey string
	var autostartState bool
	var autostartCalls int

	b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
		GetAutostart: func() (bool, error) {
			return autostartState, nil
		},
		SetAutostart: func(enabled bool) error {
			autostartCalls++
			autostartState = enabled
			return nil
		},
		ApplyHotkey: func(hotkey string) error {
			appliedHotkey = hotkey
			return nil
		},
		SaveConfigFunc: func(cfg config.Config) error {
			savedCalls++
			savedCfg = cfg
			return nil
		},
	})

	initial, err := b.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings failed: %v", err)
	}
	if initial.Hotkey != "Ctrl+Shift+P" || !initial.ShowAdvancedTab || initial.Theme != "tokyo-night" {
		t.Fatalf("unexpected initial settings: %+v", initial)
	}

	updated, err := b.SaveSettings(SettingsDTO{
		Hotkey:            "none",
		Theme:             "nord",
		RefreshIntervalMs: 100, // should clamp to 500
		ShowAdvancedTab:   false,
		Autostart:         true,
	})
	if err != nil {
		t.Fatalf("SaveSettings failed: %v", err)
	}
	if updated.RefreshIntervalMs != 500 {
		t.Fatalf("expected RefreshIntervalMs clamped to 500, got %d", updated.RefreshIntervalMs)
	}
	if updated.Theme != "nord" || updated.Hotkey != "none" || updated.ShowAdvancedTab || !updated.Autostart {
		t.Fatalf("unexpected updated settings: %+v", updated)
	}
	if savedCalls != 1 || savedCfg.RefreshIntervalMs != 500 || savedCfg.Hotkey != "none" || savedCfg.ShowAdvancedTab {
		t.Fatalf("unexpected persisted config: calls=%d cfg=%+v", savedCalls, savedCfg)
	}
	if autostartCalls != 1 || !autostartState {
		t.Fatalf("expected SetAutostart(true) called once")
	}
	if appliedHotkey != "none" {
		t.Fatalf("expected ApplyHotkey('none'), got %q", appliedHotkey)
	}

	// Invalid theme falls back to tokyo-night, and hotkey errors are returned in HotkeyError without failing save.
	b.hooks.ApplyHotkey = func(string) error {
		return errors.New("hotkey already in use")
	}
	withErr, err := b.SaveSettings(SettingsDTO{
		Hotkey:            "Ctrl+Alt+P",
		Theme:             "unsupported-theme",
		RefreshIntervalMs: 2000,
		ShowAdvancedTab:   true,
		Autostart:         true,
	})
	if err != nil {
		t.Fatalf("SaveSettings should not fail when ApplyHotkey fails: %v", err)
	}
	if withErr.Theme != "tokyo-night" {
		t.Fatalf("expected invalid theme fallback to tokyo-night, got %q", withErr.Theme)
	}
	if withErr.HotkeyError != "hotkey already in use" {
		t.Fatalf("expected HotkeyError preserved, got %q", withErr.HotkeyError)
	}

	gotAfter, err := b.GetSettings()
	if err != nil {
		t.Fatalf("GetSettings after save failed: %v", err)
	}
	if gotAfter.Hotkey != "Ctrl+Alt+P" || gotAfter.RefreshIntervalMs != 2000 {
		t.Fatalf("expected in-memory config updated, got %+v", gotAfter)
	}
}

func TestHostHooks_OpenTUIAndHideWindow(t *testing.T) {
	var opened, hidden bool
	b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
		OpenTUI: func() error {
			opened = true
			return nil
		},
		HideWindow: func() {
			hidden = true
		},
	})

	ok, err := b.OpenTUI()
	if err != nil || !ok || !opened {
		t.Fatalf("OpenTUI failed: ok=%v err=%v opened=%v", ok, err, opened)
	}

	b.HideWindow()
	if !hidden {
		t.Fatalf("expected HideWindow hook to be called")
	}
}

func TestConfigLoad_PreservesNoneAndDefaultsMissingFields(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("AppData", tmpDir)
	t.Setenv("XDG_CONFIG_HOME", tmpDir)

	cfgDir := filepath.Join(tmpDir, "portkill")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	// Legacy config missing hotkey and show_advanced_tab should inherit defaults.
	legacyJSON := []byte(`{"theme":"catppuccin","refresh_interval_ms":2000}`)
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), legacyJSON, 0o644); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	loaded := config.Load()
	if loaded.Hotkey != "Ctrl+Shift+P" || !loaded.ShowAdvancedTab || loaded.Theme != "catppuccin" {
		t.Fatalf("unexpected legacy load result: %+v", loaded)
	}

	// Explicit "none" and false must be preserved across Save/Load.
	loaded.Hotkey = "none"
	loaded.ShowAdvancedTab = false
	if err := config.Save(loaded); err != nil {
		t.Fatalf("Save config failed: %v", err)
	}
	reloaded := config.Load()
	if reloaded.Hotkey != "none" || reloaded.ShowAdvancedTab {
		t.Fatalf("expected 'none' and false preserved, got %+v", reloaded)
	}

	// Explicit empty string hotkey must also be preserved.
	raw, _ := json.Marshal(map[string]any{"hotkey": "", "show_advanced_tab": false})
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), raw, 0o644); err != nil {
		t.Fatalf("write empty hotkey config: %v", err)
	}
	emptyLoaded := config.Load()
	if emptyLoaded.Hotkey != "" || emptyLoaded.ShowAdvancedTab {
		t.Fatalf("expected explicit empty hotkey preserved, got %+v", emptyLoaded)
	}
}
