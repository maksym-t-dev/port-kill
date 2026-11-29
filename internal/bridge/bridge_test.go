package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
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
	out := make([]ports.PortEntry, 0, len(m.entries))
	for _, e := range m.entries {
		if !opts.IncludeAll && !e.IsListening() {
			continue
		}
		out = append(out, e)
	}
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
	if !scanner.lastOpts.IncludeAll {
		t.Fatalf("expected IncludeAll=true for dev tab to keep counts and safety cache consistent")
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

func TestListPorts_CountsConsistentAcrossDevAndAdvancedTabs(t *testing.T) {
	scanner := &mockScanner{entries: sampleEntries()}
	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{})

	devResp, err := b.ListPorts("dev")
	if err != nil {
		t.Fatalf("ListPorts(dev) unexpected error: %v", err)
	}
	advResp, err := b.ListPorts("advanced")
	if err != nil {
		t.Fatalf("ListPorts(advanced) unexpected error: %v", err)
	}

	if devResp.DevCount != advResp.DevCount || devResp.DevCount != 2 {
		t.Fatalf("expected identical DevCount=2 across tabs, got dev=%d advanced=%d", devResp.DevCount, advResp.DevCount)
	}
	if devResp.TotalCount != advResp.TotalCount || devResp.TotalCount != 4 {
		t.Fatalf("expected identical TotalCount=4 across tabs, got dev=%d advanced=%d", devResp.TotalCount, advResp.TotalCount)
	}
	if len(devResp.Items) != 2 {
		t.Fatalf("expected 2 items on dev tab, got %d", len(devResp.Items))
	}
	if len(advResp.Items) != 4 {
		t.Fatalf("expected 4 items on advanced tab, got %d", len(advResp.Items))
	}

	// Re-run dev tab and verify lastEntries still caches all PIDs including system and non-listening sockets.
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("second ListPorts(dev) unexpected error: %v", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, pid := range []int32{1001, 1002, 1003, 880} {
		if _, ok := b.lastEntries[pid]; !ok {
			t.Fatalf("expected PID %d to be present in lastEntries cache after dev tab scan", pid)
		}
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
			ProcessName: coreSystemProcessName(),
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
		1300,               // core OS process name caught by AssessSafety
		coreSystemPID(),    // core OS kernel/init PID caught by AssessSafety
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

func coreSystemProcessName() string {
	if runtime.GOOS == "windows" {
		return "svchost.exe"
	}
	return "systemd"
}

func coreSystemPID() int32 {
	if runtime.GOOS == "windows" {
		return 4
	}
	return 1
}

func TestKillPort_BlocksUncachedSystemAndInaccessibleProcesses(t *testing.T) {
	killer := &mockKiller{}
	b := New(&mockScanner{}, killer, config.Default(), HostHooks{})

	// 1. Uncached core OS process must be blocked via live inspection + AssessSafety.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: coreSystemProcessName()}, nil
	}
	sysResp, err := b.KillPort(4242, false)
	if err != nil {
		t.Fatalf("KillPort(uncached system) unexpected error: %v", err)
	}
	if sysResp.Success || sysResp.Error != protectedProcessError {
		t.Fatalf("expected uncached system process blocked with %q, got %+v", protectedProcessError, sysResp)
	}

	// 2. Uncached process returning access denied (via error) must be blocked.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{}, os.ErrPermission
	}
	deniedResp, err := b.KillPort(4243, false)
	if err != nil {
		t.Fatalf("KillPort(uncached access denied) unexpected error: %v", err)
	}
	if deniedResp.Success || deniedResp.Error != protectedProcessError {
		t.Fatalf("expected uncached access-denied process blocked with %q, got %+v", protectedProcessError, deniedResp)
	}

	// 3. Uncached process returning accessDenied flag must also be blocked.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "protected-svc.exe", accessDenied: true}, nil
	}
	flagDeniedResp, err := b.KillPort(4244, false)
	if err != nil {
		t.Fatalf("KillPort(uncached accessDenied flag) unexpected error: %v", err)
	}
	if flagDeniedResp.Success || flagDeniedResp.Error != protectedProcessError {
		t.Fatalf("expected uncached accessDenied-flagged process blocked with %q, got %+v", protectedProcessError, flagDeniedResp)
	}

	// 4. Uncached non-running process must not invoke killer.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{notFound: true}, nil
	}
	missingResp, err := b.KillPort(4245, false)
	if err != nil {
		t.Fatalf("KillPort(uncached notFound) unexpected error: %v", err)
	}
	if missingResp.Success || missingResp.Error == "" {
		t.Fatalf("expected uncached missing process to fail cleanly, got %+v", missingResp)
	}

	if len(killer.calls) != 0 {
		t.Fatalf("killer.Kill must not be called for blocked/missing uncached PIDs, got %+v", killer.calls)
	}

	// 5. Uncached normal accessible user process should succeed.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "node.exe", createTime: 1700000000000}, nil
	}
	okResp, err := b.KillPort(4246, false)
	if err != nil {
		t.Fatalf("KillPort(uncached normal) unexpected error: %v", err)
	}
	if !okResp.Success || len(killer.calls) != 1 || killer.calls[0].pid != 4246 {
		t.Fatalf("expected uncached normal process to be killed, resp=%+v calls=%+v", okResp, killer.calls)
	}
}

func TestKillPort_BlocksPIDReuseOnCreateTimeMismatch(t *testing.T) {
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         2001,
			ProcessName: "node.exe",
			CreateTime:  1700000000000,
			Category:    ports.CategoryRuntime,
			IsSystem:    false,
		},
	}

	scanner := &mockScanner{entries: entries}
	killer := &mockKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})

	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	// Live process has a different CreateTime -> PID was reused -> must block.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{
			name:       "python.exe",
			createTime: 1700000099999,
		}, nil
	}

	reusedResp, err := b.KillPort(2001, false)
	if err != nil {
		t.Fatalf("KillPort(reused PID) unexpected error: %v", err)
	}
	if reusedResp.Success {
		t.Fatalf("KillPort must fail when CreateTime mismatches (PID reused)")
	}
	if !strings.Contains(strings.ToLower(reusedResp.Error), "reused") {
		t.Fatalf("expected PID reuse error message, got %q", reusedResp.Error)
	}
	if len(killer.calls) != 0 {
		t.Fatalf("killer.Kill must not be called on PID reuse, got %+v", killer.calls)
	}

	// Live process fails inspection with access denied (e.g. reused by elevated service) -> must block.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{}, os.ErrPermission
	}
	deniedResp, err := b.KillPort(2001, false)
	if err != nil {
		t.Fatalf("KillPort(reused elevated PID) unexpected error: %v", err)
	}
	if deniedResp.Success || deniedResp.Error != protectedProcessError {
		t.Fatalf("expected protected error on inaccessible live process, got %+v", deniedResp)
	}
	if len(killer.calls) != 0 {
		t.Fatalf("killer.Kill must not be called when live inspection is access denied, got %+v", killer.calls)
	}

	// Live process has matching CreateTime -> kill proceeds normally.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{
			name:       "node.exe",
			createTime: 1700000000000,
		}, nil
	}
	okResp, err := b.KillPort(2001, false)
	if err != nil {
		t.Fatalf("KillPort(matching CreateTime) unexpected error: %v", err)
	}
	if !okResp.Success || len(killer.calls) != 1 || killer.calls[0].pid != 2001 {
		t.Fatalf("expected KillPort to succeed when CreateTime matches, resp=%+v calls=%+v", okResp, killer.calls)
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
	wantDefaultHotkey := config.Default().Hotkey
	if initial.Hotkey != wantDefaultHotkey || !initial.ShowAdvancedTab || initial.Theme != "tokyo-night" {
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
	t.Setenv("HOME", tmpDir)

	cfgPath, err := config.Path()
	if err != nil {
		t.Fatalf("config.Path(): %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o755); err != nil {
		t.Fatalf("mkdir config dir: %v", err)
	}

	// Legacy config missing hotkey and show_advanced_tab should inherit defaults.
	legacyJSON := []byte(`{"theme":"catppuccin","refresh_interval_ms":2000}`)
	if err := os.WriteFile(cfgPath, legacyJSON, 0o644); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	loaded := config.Load()
	if loaded.Hotkey != config.Default().Hotkey || !loaded.ShowAdvancedTab || loaded.Theme != "catppuccin" {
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
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatalf("write empty hotkey config: %v", err)
	}
	emptyLoaded := config.Load()
	if emptyLoaded.Hotkey != "" || emptyLoaded.ShowAdvancedTab {
		t.Fatalf("expected explicit empty hotkey preserved, got %+v", emptyLoaded)
	}
}
