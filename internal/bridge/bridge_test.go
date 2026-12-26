// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/config"
	"github.com/maksym-t-dev/port-kill/internal/ports"
	"github.com/maksym-t-dev/port-kill/internal/process"
	"github.com/maksym-t-dev/port-kill/internal/testutil"
)

type mockScanner struct {
	mu       sync.Mutex
	entries  []ports.PortEntry
	err      error
	lastOpts ports.ScanOptions
}

func (m *mockScanner) Scan(_ context.Context, opts ports.ScanOptions) ([]ports.PortEntry, error) {
	m.mu.Lock()
	m.lastOpts = opts
	err := m.err
	entries := m.entries
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	out := make([]ports.PortEntry, 0, len(entries))
	for _, e := range entries {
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
	mu     sync.Mutex
	calls  []killCall
	result process.KillResult
}

func (m *mockKiller) Kill(_ context.Context, pid int32, mode process.KillMode) process.KillResult {
	m.mu.Lock()
	m.calls = append(m.calls, killCall{pid: pid, mode: mode})
	res := m.result
	m.mu.Unlock()
	res.PID = pid
	if res.KilledCount == 0 && res.Err == nil {
		res.KilledCount = 1
	}
	return res
}

type safeKillCall struct {
	pid  int32
	opts process.KillOptions
}

type mockSafeKiller struct {
	mockKiller
	safeCalls []safeKillCall
}

func (m *mockSafeKiller) KillWithOptions(_ context.Context, pid int32, opts process.KillOptions) process.KillResult {
	m.mu.Lock()
	m.safeCalls = append(m.safeCalls, safeKillCall{pid: pid, opts: opts})
	res := m.result
	m.mu.Unlock()
	res.PID = pid
	if res.KilledCount == 0 && res.Err == nil {
		res.KilledCount = 1
	}
	return res
}

var (
	sampleNodePID   = testutil.SafePID(1)
	sampleParentPID = testutil.SafePID(2)
	sampleUDPPID    = testutil.SafePID(3)
	sampleCurlPID   = testutil.SafePID(4)
	sampleSystemPID = testutil.SafePID(5)
)

func sampleEntries() []ports.PortEntry {
	return []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         sampleNodePID,
			PPID:        sampleParentPID,
			ParentName:  "powershell.exe",
			ProcessName: "node.exe",
			Cmdline:     "node server.js",
			MemoryRSS:   52 * 1024 * 1024,
			CreateTime:  1700000001001,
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
			PID:         sampleUDPPID,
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
			PID:         sampleCurlPID,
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
			PID:          sampleSystemPID,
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
		if item.PID == sampleSystemPID {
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
		t.Fatalf("expected system entry PID %d in advanced tab", sampleSystemPID)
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
	for _, pid := range []int32{sampleNodePID, sampleUDPPID, sampleCurlPID, sampleSystemPID} {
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
	cachedSystemPID := testutil.SafePID(11)
	coreNamePID := testutil.SafePID(12)

	entries := []ports.PortEntry{
		{
			Port:        135,
			Protocol:    ports.ProtoTCP,
			Status:      "LISTEN",
			PID:         cachedSystemPID,
			ProcessName: "custom-protected.exe",
			IsSystem:    true,
		},
		{
			Port:        445,
			Protocol:    ports.ProtoTCP,
			Status:      "LISTEN",
			PID:         coreNamePID,
			ProcessName: coreSystemProcessName(),
			// Intentionally false to prove AssessSafety still protects core OS processes.
			IsSystem: false,
		},
		{
			Port:        4450,
			Protocol:    ports.ProtoTCP,
			Status:      "LISTEN",
			PID:         coreSystemPID(),
			ProcessName: "custom-kernel-alias",
			// Intentionally false to prove AssessSafety still protects core OS kernel/init PID.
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
		cachedSystemPID,    // cached IsSystem=true
		coreNamePID,        // core OS process name caught by AssessSafety
		coreSystemPID(),    // core OS kernel/init PID caught by AssessSafety
		0,                  // System Idle
		-5,                 // invalid PID
		int32(os.Getpid()), // self PID
	}

	for _, pid := range protectedPIDs {
		resp, err := b.KillPort(pid, false, false)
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

	// Uncached core system PID must be rejected by the active-port-list allowlist without invoking killer.
	uncachedBridge := New(&mockScanner{}, killer, config.Default(), HostHooks{})
	uncachedResp, err := uncachedBridge.KillPort(coreSystemPID(), false, false)
	if err != nil {
		t.Fatalf("KillPort(uncached %d) returned unexpected error: %v", coreSystemPID(), err)
	}
	if uncachedResp.Success || !strings.Contains(uncachedResp.Error, "not in the active port list") {
		t.Fatalf("KillPort(uncached %d) = %+v, want not-in-active-port-list error", coreSystemPID(), uncachedResp)
	}

	if len(killer.calls) != 0 {
		t.Fatalf("killer.Kill must never be called for protected PIDs, got %d calls: %+v", len(killer.calls), killer.calls)
	}
}

func TestKillPort_KillsNormalProcessGracefulAndTree(t *testing.T) {
	scanner := &mockScanner{entries: sampleEntries()}
	killer := &mockKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "node.exe", createTime: 1700000001001}, nil
	}

	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	resp, err := b.KillPort(sampleNodePID, false, false)
	if err != nil {
		t.Fatalf("KillPort graceful unexpected error: %v", err)
	}
	if !resp.Success || resp.PID != sampleNodePID || resp.KilledCount != 1 {
		t.Fatalf("unexpected graceful kill response: %+v", resp)
	}

	killer.result = process.KillResult{KilledCount: 3}
	treeResp, err := b.KillPort(sampleNodePID, true, false)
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
	failResp, err := b.KillPort(sampleNodePID, false, false)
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
	sysPID := testutil.SafePID(21)
	deniedErrPID := testutil.SafePID(22)
	deniedFlagPID := testutil.SafePID(23)
	missingPID := testutil.SafePID(24)
	normalPID := testutil.SafePID(25)

	killer := &mockKiller{}
	b := New(&mockScanner{}, killer, config.Default(), HostHooks{})

	cases := []struct {
		name    string
		pid     int32
		inspect processInspector
	}{
		{
			name: "uncached core OS process",
			pid:  sysPID,
			inspect: func(_ context.Context, _ int32) (processInfo, error) {
				return processInfo{name: coreSystemProcessName()}, nil
			},
		},
		{
			name: "uncached access denied error",
			pid:  deniedErrPID,
			inspect: func(_ context.Context, _ int32) (processInfo, error) {
				return processInfo{}, os.ErrPermission
			},
		},
		{
			name: "uncached accessDenied flag",
			pid:  deniedFlagPID,
			inspect: func(_ context.Context, _ int32) (processInfo, error) {
				return processInfo{name: "protected-svc.exe", accessDenied: true}, nil
			},
		},
		{
			name: "uncached notFound process",
			pid:  missingPID,
			inspect: func(_ context.Context, _ int32) (processInfo, error) {
				return processInfo{notFound: true}, nil
			},
		},
		{
			name: "uncached normal user process",
			pid:  normalPID,
			inspect: func(_ context.Context, _ int32) (processInfo, error) {
				return processInfo{name: "node.exe", createTime: 1700000000000}, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b.inspectProcess = tc.inspect
			resp, err := b.KillPort(tc.pid, false, false)
			if err != nil {
				t.Fatalf("KillPort(%s) unexpected error: %v", tc.name, err)
			}
			if resp.Success || !strings.Contains(resp.Error, "not in the active port list") {
				t.Fatalf("expected %s rejected with not-in-active-port-list error, got %+v", tc.name, resp)
			}
		})
	}

	if len(killer.calls) != 0 {
		t.Fatalf("killer.Kill must never be called for any uncached PID, got %+v", killer.calls)
	}
}

func TestKillPort_BlocksPIDReuseOnCreateTimeMismatch(t *testing.T) {
	pid := testutil.SafePID(31)

	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         pid,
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

	reusedResp, err := b.KillPort(pid, false, false)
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
	deniedResp, err := b.KillPort(pid, false, false)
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
	okResp, err := b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(matching CreateTime) unexpected error: %v", err)
	}
	if !okResp.Success || len(killer.calls) != 1 || killer.calls[0].pid != pid {
		t.Fatalf("expected KillPort to succeed when CreateTime matches, resp=%+v calls=%+v", okResp, killer.calls)
	}
}

func TestKillPort_CachedZeroCreateTimeAlwaysInspectsAndFailsClosed(t *testing.T) {
	pid := testutil.SafePID(32)

	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         pid,
			ProcessName: "node.exe",
			CreateTime:  0,
			Category:    ports.CategoryRuntime,
		},
	}

	scanner := &mockScanner{entries: entries}
	killer := &mockSafeKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	// 1. Live inspect reports notFound (via flag or error) -> must refuse without calling killer.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{notFound: true}, nil
	}
	resp, err := b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(notFound flag) error: %v", err)
	}
	if resp.Success || !strings.Contains(resp.Error, "not running") {
		t.Fatalf("expected not running response, got %+v", resp)
	}

	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{}, errors.New("no such process")
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(notFound err) error: %v", err)
	}
	if resp.Success || !strings.Contains(resp.Error, "not running") {
		t.Fatalf("expected not running response on err, got %+v", resp)
	}

	// 2. Live inspect reports accessDenied -> must fail closed as protected.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{}, os.ErrPermission
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(accessDenied err) error: %v", err)
	}
	if resp.Success || resp.Error != protectedProcessError {
		t.Fatalf("expected protected error on permission err, got %+v", resp)
	}

	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "node.exe", accessDenied: true}, nil
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(accessDenied flag) error: %v", err)
	}
	if resp.Success || resp.Error != protectedProcessError {
		t.Fatalf("expected protected error on accessDenied flag, got %+v", resp)
	}

	// 3. Live inspect finds process name mismatch -> must refuse.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "python.exe", createTime: 1700000005000}, nil
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(name mismatch) error: %v", err)
	}
	if resp.Success || !strings.Contains(strings.ToLower(resp.Error), "mismatch") {
		t.Fatalf("expected process identity mismatch error, got %+v", resp)
	}

	if len(killer.safeCalls) != 0 || len(killer.calls) != 0 {
		t.Fatalf("killer must not be invoked on failed live inspections, safeCalls=%+v calls=%+v", killer.safeCalls, killer.calls)
	}

	// 4. Live inspect succeeds with matching name -> uses live createTime for SafeKiller.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "NODE.EXE", createTime: 1700000005000}, nil
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(matching name) error: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected success when live inspect matches, got %+v", resp)
	}
	if len(killer.safeCalls) != 1 || killer.safeCalls[0].opts.ExpectedCreateTime != 1700000005000 {
		t.Fatalf("expected SafeKiller call with ExpectedCreateTime=1700000005000, got %+v", killer.safeCalls)
	}
}

func TestKillPort_CachedPositiveCreateTimeFailsClosedOnMissingLiveCreateTimeAndNameMismatch(t *testing.T) {
	pid := testutil.SafePID(33)

	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         pid,
			ProcessName: "node.exe",
			CreateTime:  1700000002000,
			Category:    ports.CategoryRuntime,
		},
	}

	scanner := &mockScanner{entries: entries}
	killer := &mockSafeKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	// Missing live createTime when cached CreateTime > 0 must fail closed.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "node.exe", createTime: 0}, nil
	}
	resp, err := b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(missing live createTime) error: %v", err)
	}
	if resp.Success || !strings.Contains(strings.ToLower(resp.Error), "cannot verify process identity") {
		t.Fatalf("expected cannot verify process identity error, got %+v", resp)
	}

	// Name mismatch even with matching createTime must fail closed.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "python.exe", createTime: 1700000002000}, nil
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(name mismatch) error: %v", err)
	}
	if resp.Success || !strings.Contains(strings.ToLower(resp.Error), "mismatch") {
		t.Fatalf("expected process identity mismatch error, got %+v", resp)
	}

	if len(killer.safeCalls) != 0 {
		t.Fatalf("SafeKiller must not be invoked, got %+v", killer.safeCalls)
	}
}

func TestKillPort_ContainerHostConfirmation(t *testing.T) {
	cachedDockerPID := testutil.SafePID(41)
	uncachedDockerPID := testutil.SafePID(42)

	entries := []ports.PortEntry{
		{
			Port:          5432,
			Protocol:      ports.ProtoTCP,
			Family:        "IPv4",
			LocalAddr:     "127.0.0.1",
			Status:        "LISTEN",
			PID:           cachedDockerPID,
			ProcessName:   "com.docker.backend.exe",
			CreateTime:    1700000003000,
			Category:      ports.CategoryContainer,
			ContainerHost: true,
		},
	}

	scanner := &mockScanner{entries: entries}
	killer := &mockSafeKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	// 1. Cached ContainerHost blocked when confirmSensitive=false.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "com.docker.backend.exe", createTime: 1700000003000}, nil
	}
	resp, err := b.KillPort(cachedDockerPID, false, false)
	if err != nil {
		t.Fatalf("KillPort(container unconfirmed) error: %v", err)
	}
	if resp.Success || resp.Error != "Confirmation required to terminate Docker container host process" {
		t.Fatalf("expected confirmation required error, got %+v", resp)
	}
	if len(killer.safeCalls) != 0 {
		t.Fatalf("killer must not be called without confirmation, got %+v", killer.safeCalls)
	}

	// 2. Cached ContainerHost succeeds when confirmSensitive=true.
	resp, err = b.KillPort(cachedDockerPID, false, true)
	if err != nil {
		t.Fatalf("KillPort(container confirmed) error: %v", err)
	}
	if !resp.Success || len(killer.safeCalls) != 1 || killer.safeCalls[0].pid != cachedDockerPID {
		t.Fatalf("expected confirmed container host kill to succeed, resp=%+v calls=%+v", resp, killer.safeCalls)
	}

	// 3. Uncached dockerd must be rejected before live inspection.
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "dockerd", createTime: 1700000004000}, nil
	}
	resp, err = b.KillPort(uncachedDockerPID, false, false)
	if err != nil {
		t.Fatalf("KillPort(uncached dockerd) error: %v", err)
	}
	if resp.Success || !strings.Contains(resp.Error, "not in the active port list") {
		t.Fatalf("expected uncached dockerd rejected with not-in-active-port-list error, got %+v", resp)
	}
	if len(killer.safeCalls) != 1 {
		t.Fatalf("killer must not be called for uncached dockerd, got %+v", killer.safeCalls)
	}

	// 4. Once cached (even with ContainerHost=false), dockerd is detected via ports.IsContainerHostName(info.name).
	scanner.entries = append(scanner.entries, ports.PortEntry{
		Port:          2375,
		Protocol:      ports.ProtoTCP,
		Family:        "IPv4",
		LocalAddr:     "127.0.0.1",
		Status:        "LISTEN",
		PID:           uncachedDockerPID,
		ProcessName:   "dockerd",
		CreateTime:    1700000004000,
		Category:      ports.CategoryContainer,
		ContainerHost: false,
	})
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("second ListPorts failed: %v", err)
	}

	resp, err = b.KillPort(uncachedDockerPID, false, false)
	if err != nil {
		t.Fatalf("KillPort(cached dockerd unconfirmed) error: %v", err)
	}
	if resp.Success || resp.Error != "Confirmation required to terminate Docker container host process" {
		t.Fatalf("expected confirmation required for cached dockerd, got %+v", resp)
	}
	if len(killer.safeCalls) != 1 {
		t.Fatalf("killer must not be called for unconfirmed cached dockerd, got %+v", killer.safeCalls)
	}

	resp, err = b.KillPort(uncachedDockerPID, true, true)
	if err != nil {
		t.Fatalf("KillPort(cached dockerd confirmed) error: %v", err)
	}
	if !resp.Success || len(killer.safeCalls) != 2 {
		t.Fatalf("expected confirmed cached dockerd kill to succeed, resp=%+v calls=%+v", resp, killer.safeCalls)
	}
	if killer.safeCalls[1].opts.Mode != process.ModeTree || killer.safeCalls[1].opts.ExpectedCreateTime != 1700000004000 {
		t.Fatalf("unexpected SafeKiller options for dockerd: %+v", killer.safeCalls[1])
	}
}

func TestKillPort_SafeKillerReceivesExpectedCreateTime(t *testing.T) {
	pid := testutil.SafePID(51)

	entries := []ports.PortEntry{
		{
			Port:        8080,
			Protocol:    ports.ProtoTCP,
			Family:      "IPv4",
			LocalAddr:   "127.0.0.1",
			Status:      "LISTEN",
			PID:         pid,
			ProcessName: "api.exe",
			CreateTime:  1700000009999,
			Category:    ports.CategoryRuntime,
		},
	}

	scanner := &mockScanner{entries: entries}
	killer := &mockSafeKiller{}
	b := New(scanner, killer, config.Default(), HostHooks{})
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "api.exe", createTime: 1700000009999}, nil
	}

	resp, err := b.KillPort(pid, true, false)
	if err != nil {
		t.Fatalf("KillPort error: %v", err)
	}
	if !resp.Success {
		t.Fatalf("expected KillPort success, got %+v", resp)
	}
	if len(killer.calls) != 0 {
		t.Fatalf("expected KillWithOptions instead of plain Kill, got plain calls=%+v", killer.calls)
	}
	if len(killer.safeCalls) != 1 {
		t.Fatalf("expected 1 safeCall, got %d", len(killer.safeCalls))
	}
	if killer.safeCalls[0].pid != pid ||
		killer.safeCalls[0].opts.Mode != process.ModeTree ||
		killer.safeCalls[0].opts.ExpectedCreateTime != 1700000009999 {
		t.Fatalf("unexpected safeKillCall: %+v", killer.safeCalls[0])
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

func TestBridgeGetAppInfo(t *testing.T) {
	b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{})
	info := b.GetAppInfo()
	if info.Name != "PortKill" {
		t.Fatalf("unexpected Name: %q", info.Name)
	}
	if info.Version == "" {
		t.Fatalf("expected non-empty Version")
	}
	if info.License != "GPL-3.0-only" {
		t.Fatalf("unexpected License: %q", info.License)
	}
	if !strings.Contains(info.Copyright, "maksym-t-dev") {
		t.Fatalf("unexpected Copyright: %q", info.Copyright)
	}
	if info.SourceURL != "https://github.com/maksym-t-dev/port-kill" {
		t.Fatalf("unexpected SourceURL: %q", info.SourceURL)
	}
}

func TestListPorts_HiddenItemsInDevAndEmptyInAdvanced(t *testing.T) {
	visibleDir := t.TempDir()
	hiddenDir := t.TempDir()
	dirtyPID := testutil.SafePID(6)

	dirtyEntries := sampleEntries()
	dirtyEntries[0].Cwd = visibleDir
	dirtyEntries = append(dirtyEntries, ports.PortEntry{
		Port:           5432,
		Protocol:       ports.Protocol("TCP\x1b[31m\x1b[0m"),
		Family:         "IPv4",
		LocalAddr:      "127.0.0.1\x07",
		RemoteAddr:     "127.0.0.1:59000\u202e",
		Status:         "TIME_WAIT\n",
		PID:            dirtyPID,
		ProcessName:    "pg\x1b[31m-client\x1b[0m.exe",
		Cmdline:        "psql --password=supersecret",
		Exe:            `C:\Program Files\pg\psql.exe`,
		Cwd:            hiddenDir,
		Tag:            "Postgres\u202e",
		Category:       ports.CategoryDB,
		IsSystem:       true,
		SystemReason:   "Protected\nService",
		ContainerName:  "db\x1b[1m-1\x1b[0m",
		ContainerImage: "postgres:16\x07",
		ContainerID:    "abc123\x1b[2J",
	})

	scanner := &mockScanner{entries: dirtyEntries}
	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{})

	devResp, err := b.ListPorts("dev")
	if err != nil {
		t.Fatalf("ListPorts(dev) unexpected error: %v", err)
	}
	if len(devResp.Items) != 2 {
		t.Fatalf("expected 2 visible dev items, got %d", len(devResp.Items))
	}
	if devResp.DevCount != 2 || devResp.TotalCount != 5 {
		t.Fatalf("unexpected counts: dev=%d total=%d", devResp.DevCount, devResp.TotalCount)
	}
	if len(devResp.HiddenItems) != 3 {
		t.Fatalf("expected 3 hidden items (curl ESTABLISHED, svchost system LISTEN, pg TIME_WAIT), got %d", len(devResp.HiddenItems))
	}

	b.mu.Lock()
	devCacheCount := len(b.lastEntries)
	devAllowedURLs := make(map[string]struct{}, len(b.allowedURLs))
	for k := range b.allowedURLs {
		devAllowedURLs[k] = struct{}{}
	}
	devAllowedFolders := make(map[string]struct{}, len(b.allowedFolders))
	for k := range b.allowedFolders {
		devAllowedFolders[k] = struct{}{}
	}
	b.mu.Unlock()

	visibleResolved := filepath.Clean(visibleDir)
	if r, err := filepath.EvalSymlinks(visibleDir); err == nil {
		visibleResolved = filepath.Clean(r)
	}
	hiddenResolved := filepath.Clean(hiddenDir)
	if r, err := filepath.EvalSymlinks(hiddenDir); err == nil {
		hiddenResolved = filepath.Clean(r)
	}

	if devCacheCount != 5 {
		t.Fatalf("expected 5 cached PIDs in lastEntries after dev scan, got %d", devCacheCount)
	}
	if _, ok := devAllowedURLs["http://localhost:3000"]; !ok {
		t.Fatalf("expected visible dev URL in allowedURLs, got %+v", devAllowedURLs)
	}
	if _, ok := devAllowedURLs["http://localhost:135"]; ok {
		t.Fatalf("hidden listening system URL must NOT be in allowedURLs after dev scan, got %+v", devAllowedURLs)
	}
	if _, ok := devAllowedFolders[visibleResolved]; !ok {
		t.Fatalf("expected visible Cwd in allowedFolders, got %+v", devAllowedFolders)
	}
	if _, ok := devAllowedFolders[hiddenResolved]; ok {
		t.Fatalf("hidden Cwd must NOT be in allowedFolders after dev scan, got %+v", devAllowedFolders)
	}

	byPID := make(map[int32]HiddenPortItem, len(devResp.HiddenItems))
	for _, h := range devResp.HiddenItems {
		byPID[h.PID] = h
	}
	if _, ok := byPID[sampleNodePID]; ok {
		t.Fatalf("visible dev node PID %d must not appear in HiddenItems", sampleNodePID)
	}
	if _, ok := byPID[sampleUDPPID]; ok {
		t.Fatalf("visible dev UDP PID %d must not appear in HiddenItems", sampleUDPPID)
	}
	if _, ok := byPID[sampleCurlPID]; !ok {
		t.Fatalf("expected non-listening curl PID %d in HiddenItems", sampleCurlPID)
	}
	if sys, ok := byPID[sampleSystemPID]; !ok || !sys.IsSystem || sys.SystemReason != "Windows Service Host" {
		t.Fatalf("expected system svchost PID %d in HiddenItems, got %+v", sampleSystemPID, sys)
	}

	dirtyHidden, ok := byPID[dirtyPID]
	if !ok {
		t.Fatalf("expected dirty hidden entry in HiddenItems")
	}
	if dirtyHidden.Protocol != "TCP" || dirtyHidden.LocalAddr != "127.0.0.1" ||
		dirtyHidden.RemoteAddr != "127.0.0.1:59000" || dirtyHidden.Status != "TIME_WAIT " {
		t.Fatalf("expected sanitized network fields, got %+v", dirtyHidden)
	}
	if dirtyHidden.ProcessName != "pg-client.exe" {
		t.Fatalf("expected sanitized ProcessName, got %q", dirtyHidden.ProcessName)
	}
	if dirtyHidden.Tag != "Postgres" {
		t.Fatalf("expected sanitized Tag, got %q", dirtyHidden.Tag)
	}
	if dirtyHidden.SystemReason != "Protected Service" {
		t.Fatalf("expected sanitized SystemReason, got %q", dirtyHidden.SystemReason)
	}
	if dirtyHidden.ContainerName != "db-1" || dirtyHidden.ContainerImage != "postgres:16" || dirtyHidden.ContainerID != "abc123" {
		t.Fatalf("expected sanitized container fields, got %+v", dirtyHidden)
	}

	raw, err := json.Marshal(dirtyHidden)
	if err != nil {
		t.Fatalf("json.Marshal(HiddenPortItem) failed: %v", err)
	}
	rawStr := string(raw)
	for _, forbidden := range []string{`"cmdline"`, `"exe"`, `"cwd"`, `"local_url"`, `"url"`, "supersecret"} {
		if strings.Contains(rawStr, forbidden) {
			t.Fatalf("HiddenPortItem JSON must not contain %s: %s", forbidden, rawStr)
		}
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal(HiddenPortItem) failed: %v", err)
	}
	expectedKeys := []string{
		"port", "protocol", "local_addr", "remote_addr", "status", "pid",
		"process_name", "tag", "is_system", "system_reason",
		"container_name", "container_image", "container_id",
	}
	if len(decoded) != len(expectedKeys) {
		t.Fatalf("expected %d JSON keys on HiddenPortItem, got %d: %s", len(expectedKeys), len(decoded), rawStr)
	}
	for _, key := range expectedKeys {
		if _, exists := decoded[key]; !exists {
			t.Fatalf("expected JSON key %q on HiddenPortItem: %s", key, rawStr)
		}
	}

	advResp, err := b.ListPorts("advanced")
	if err != nil {
		t.Fatalf("ListPorts(advanced) unexpected error: %v", err)
	}
	if advResp.HiddenItems != nil {
		t.Fatalf("expected nil HiddenItems for advanced tab, got %+v", advResp.HiddenItems)
	}
	if advResp.DevCount != devResp.DevCount || advResp.TotalCount != devResp.TotalCount {
		t.Fatalf("expected identical counts between dev and advanced tabs: dev=(%d,%d) adv=(%d,%d)",
			devResp.DevCount, devResp.TotalCount, advResp.DevCount, advResp.TotalCount)
	}

	advRaw, err := json.Marshal(advResp)
	if err != nil {
		t.Fatalf("json.Marshal(advResp) failed: %v", err)
	}
	if strings.Contains(string(advRaw), `"hidden_items"`) {
		t.Fatalf("expected hidden_items omitted from advanced tab JSON: %s", string(advRaw))
	}

	b.mu.Lock()
	advCacheCount := len(b.lastEntries)
	_, advHasHiddenURL := b.allowedURLs["http://localhost:135"]
	_, advHasVisibleURL := b.allowedURLs["http://localhost:3000"]
	_, advHasHiddenFolder := b.allowedFolders[hiddenResolved]
	_, advHasVisibleFolder := b.allowedFolders[visibleResolved]
	b.mu.Unlock()
	if advCacheCount != devCacheCount {
		t.Fatalf("expected identical lastEntries cache count between dev and advanced: dev=%d adv=%d", devCacheCount, advCacheCount)
	}
	if !advHasVisibleURL || !advHasHiddenURL {
		t.Fatalf("expected both visible and hidden listening URLs allowlisted after advanced scan (visible=%v hidden=%v)", advHasVisibleURL, advHasHiddenURL)
	}
	if !advHasVisibleFolder || !advHasHiddenFolder {
		t.Fatalf("expected both visible and hidden Cwds allowlisted after advanced scan (visible=%v hidden=%v)", advHasVisibleFolder, advHasHiddenFolder)
	}
}

type blockingScanner struct {
	scanFn func(ctx context.Context, opts ports.ScanOptions) ([]ports.PortEntry, error)
}

func (s *blockingScanner) Scan(ctx context.Context, opts ports.ScanOptions) ([]ports.PortEntry, error) {
	return s.scanFn(ctx, opts)
}

func TestBridgeConcurrentStress(t *testing.T) {
	dir := t.TempDir()
	entries := sampleEntries()
	entries[0].Cwd = dir

	b := New(&mockScanner{entries: entries}, &mockSafeKiller{}, config.Default(), HostHooks{
		OpenURL:        func(string) error { return nil },
		OpenFolder:     func(string) error { return nil },
		SaveConfigFunc: func(config.Config) error { return nil },
		GetAutostart:   func() (bool, error) { return false, nil },
		SetAutostart:   func(bool) error { return nil },
		ApplyHotkey:    func(string) error { return nil },
	})
	b.inspectProcess = func(_ context.Context, pid int32) (processInfo, error) {
		return processInfo{name: "node.exe", createTime: 1700000001001}, nil
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := range 25 {
				tab := "dev"
				if (idx+j)%2 == 0 {
					tab = "advanced"
				}
				_, _ = b.ListPorts(tab)
				_, _ = b.KillPort(sampleNodePID, false, false)
				_, _ = b.OpenURL("http://localhost:3000")
				_, _ = b.OpenFolder(dir)
				_, _ = b.SaveSettings(SettingsDTO{
					Hotkey:            "none",
					Theme:             "nord",
					RefreshIntervalMs: 1000 + j*10,
					ShowAdvancedTab:   j%2 == 0,
					Autostart:         idx%2 == 0,
				})
			}
		}(i)
	}
	wg.Wait()
}

func TestSaveSettings_SecurityClampingRollbackAndHotkeyValidation(t *testing.T) {
	t.Run("clamps extreme RefreshIntervalMs", func(t *testing.T) {
		var lastSaved config.Config
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			SaveConfigFunc: func(cfg config.Config) error {
				lastSaved = cfg
				return nil
			},
		})

		cases := []struct {
			name string
			in   int
			want int
		}{
			{name: "negative", in: -500, want: config.MinRefreshIntervalMs},
			{name: "zero", in: 0, want: config.MinRefreshIntervalMs},
			{name: "above max", in: config.MaxRefreshIntervalMs + 1, want: config.MaxRefreshIntervalMs},
			{name: "math.MaxInt", in: math.MaxInt, want: config.MaxRefreshIntervalMs},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				dto, err := b.SaveSettings(SettingsDTO{
					Hotkey:            "none",
					Theme:             "tokyo-night",
					RefreshIntervalMs: tc.in,
				})
				if err != nil {
					t.Fatalf("SaveSettings(%d) unexpected error: %v", tc.in, err)
				}
				if dto.RefreshIntervalMs != tc.want || lastSaved.RefreshIntervalMs != tc.want {
					t.Fatalf("RefreshIntervalMs(%d) = dto:%d saved:%d, want %d", tc.in, dto.RefreshIntervalMs, lastSaved.RefreshIntervalMs, tc.want)
				}
			})
		}
	})

	t.Run("rolls back autostart when SaveConfigFunc fails", func(t *testing.T) {
		autostart := false
		var setHistory []bool
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			GetAutostart: func() (bool, error) {
				return autostart, nil
			},
			SetAutostart: func(enabled bool) error {
				setHistory = append(setHistory, enabled)
				autostart = enabled
				return nil
			},
			SaveConfigFunc: func(config.Config) error {
				return errors.New("disk full")
			},
		})

		_, err := b.SaveSettings(SettingsDTO{
			Hotkey:            "none",
			Theme:             "nord",
			RefreshIntervalMs: 1500,
			Autostart:         true,
		})
		if err == nil || !strings.Contains(err.Error(), "disk full") {
			t.Fatalf("expected SaveConfigFunc error, got %v", err)
		}
		if autostart {
			t.Fatal("expected autostart rolled back to false")
		}
		if len(setHistory) != 2 || !setHistory[0] || setHistory[1] {
			t.Fatalf("expected SetAutostart history [true, false], got %v", setHistory)
		}
	})

	t.Run("rejects oversized Hotkey", func(t *testing.T) {
		saveCalled := false
		b := New(&mockScanner{}, &mockKiller{}, config.Default(), HostHooks{
			SaveConfigFunc: func(config.Config) error {
				saveCalled = true
				return nil
			},
		})

		oversized := strings.Repeat("A", config.MaxHotkeyLen+1)
		_, err := b.SaveSettings(SettingsDTO{
			Hotkey:            oversized,
			Theme:             "tokyo-night",
			RefreshIntervalMs: 1500,
		})
		if err == nil {
			t.Fatal("expected error for oversized hotkey")
		}
		if saveCalled {
			t.Fatal("SaveConfigFunc must not be called for oversized hotkey")
		}
	})
}

func TestToPortItem_SanitizesNetworkAndKeyFields(t *testing.T) {
	entry := ports.PortEntry{
		Port:        8080,
		Protocol:    ports.Protocol("TCP\x1b[31m\u202E"),
		Family:      "IPv4\x1b[2J\x07",
		LocalAddr:   "127.0.0.1\r\n",
		RemoteAddr:  "10.0.0.1:9000\x1b]0;Evil\x07\u2066",
		Status:      "ESTABLISHED\x1b[32m",
		PID:         testutil.SafePID(77),
		Category:    ports.Category("web\x1b[33m\u202E"),
		ContainerID: "deadbeef\x1b[1m\x00",
	}

	item := toPortItem(entry, false)
	for name, val := range map[string]string{
		"Protocol":    item.Protocol,
		"Family":      item.Family,
		"LocalAddr":   item.LocalAddr,
		"RemoteAddr":  item.RemoteAddr,
		"Status":      item.Status,
		"Category":    item.Category,
		"ContainerID": item.ContainerID,
		"Key":         item.Key,
	} {
		if strings.ContainsAny(val, "\x1b\x00\x07\r\n") || strings.Contains(val, "\u202E") || strings.Contains(val, "\u2066") || strings.Contains(val, "Evil") {
			t.Fatalf("%s contains unsanitized control/ANSI/BiDi characters: %q", name, val)
		}
	}
	if item.Protocol != "TCP" || item.Family != "IPv4" || item.Status != "ESTABLISHED" || item.Category != "web" || item.ContainerID != "deadbeef" {
		t.Fatalf("unexpected sanitized field values: %+v", item)
	}
	if !strings.Contains(item.Key, "ESTABLISHED") || !strings.Contains(item.Key, "10.0.0.1:9000") {
		t.Fatalf("expected Key to contain sanitized status and remoteAddr, got %q", item.Key)
	}
}

func TestKillPort_FailsClosedOnDoubleZeroCreateTimeOrEmptyLiveName(t *testing.T) {
	pid := testutil.SafePID(88)
	entries := []ports.PortEntry{
		{
			Port:        3000,
			Protocol:    ports.ProtoTCP,
			Status:      "LISTEN",
			PID:         pid,
			ProcessName: "node.exe",
			CreateTime:  0,
		},
	}

	killer := &mockSafeKiller{}
	b := New(&mockScanner{entries: entries}, killer, config.Default(), HostHooks{})
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("ListPorts failed: %v", err)
	}

	// Double-zero CreateTime (cached == 0 and live == 0) must fail closed.
	b.inspectProcess = func(_ context.Context, _ int32) (processInfo, error) {
		return processInfo{name: "node.exe", createTime: 0}, nil
	}
	resp, err := b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(double-zero CT) error: %v", err)
	}
	if resp.Success || !strings.Contains(strings.ToLower(resp.Error), "cannot verify process identity") {
		t.Fatalf("expected double-zero CreateTime to fail closed, got %+v", resp)
	}

	// Empty / whitespace-only live process name with positive createTime must fail closed.
	b.inspectProcess = func(_ context.Context, _ int32) (processInfo, error) {
		return processInfo{name: "   ", createTime: 1700000005000}, nil
	}
	resp, err = b.KillPort(pid, false, false)
	if err != nil {
		t.Fatalf("KillPort(empty live name) error: %v", err)
	}
	if resp.Success || !strings.Contains(strings.ToLower(resp.Error), "cannot verify process identity") {
		t.Fatalf("expected empty live name to fail closed, got %+v", resp)
	}

	if len(killer.safeCalls) != 0 || len(killer.calls) != 0 {
		t.Fatalf("killer must not be called when identity cannot be verified, safeCalls=%+v calls=%+v", killer.safeCalls, killer.calls)
	}
}

func TestListPorts_OutOfOrderScanDoesNotOverwriteNewerCacheOrAllowlist(t *testing.T) {
	oldDir := t.TempDir()
	newDir := t.TempDir()
	oldPID := testutil.SafePID(91)
	newPID := testutil.SafePID(92)

	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	var callNum int
	var callMu sync.Mutex

	scanner := &blockingScanner{
		scanFn: func(_ context.Context, _ ports.ScanOptions) ([]ports.PortEntry, error) {
			callMu.Lock()
			callNum++
			n := callNum
			callMu.Unlock()
			if n == 1 {
				close(oldStarted)
				<-releaseOld
				return []ports.PortEntry{{
					Port:        3001,
					Protocol:    ports.ProtoTCP,
					Status:      "LISTEN",
					PID:         oldPID,
					ProcessName: "old.exe",
					Cwd:         oldDir,
				}}, nil
			}
			return []ports.PortEntry{{
				Port:        4001,
				Protocol:    ports.ProtoTCP,
				Status:      "LISTEN",
				PID:         newPID,
				ProcessName: "new.exe",
				Cwd:         newDir,
			}}, nil
		},
	}

	var devCounts []int
	var countsMu sync.Mutex
	b := New(scanner, &mockKiller{}, config.Default(), HostHooks{
		OpenURL:    func(string) error { return nil },
		OpenFolder: func(string) error { return nil },
		OnDevCountChanged: func(c int) {
			countsMu.Lock()
			devCounts = append(devCounts, c)
			countsMu.Unlock()
		},
	})

	oldDone := make(chan error, 1)
	go func() {
		_, err := b.ListPorts("dev")
		oldDone <- err
	}()
	<-oldStarted

	// Second scan completes first with newer entry.
	if _, err := b.ListPorts("dev"); err != nil {
		t.Fatalf("newer ListPorts failed: %v", err)
	}

	// Now let the older scan finish.
	close(releaseOld)
	if err := <-oldDone; err != nil {
		t.Fatalf("older ListPorts failed: %v", err)
	}

	b.mu.Lock()
	_, hasOldPID := b.lastEntries[oldPID]
	_, hasNewPID := b.lastEntries[newPID]
	b.mu.Unlock()
	if hasOldPID || !hasNewPID {
		t.Fatalf("stale scan overwrote lastEntries: hasOld=%v hasNew=%v", hasOldPID, hasNewPID)
	}

	if resp, _ := b.OpenURL("http://localhost:3001"); resp.Success {
		t.Fatalf("stale URL must not be allowlisted after out-of-order completion")
	}
	if resp, _ := b.OpenURL("http://localhost:4001"); !resp.Success {
		t.Fatalf("newer URL must remain allowlisted, got %+v", resp)
	}
	if resp, _ := b.OpenFolder(oldDir); resp.Success {
		t.Fatalf("stale folder must not be allowlisted after out-of-order completion")
	}
	if resp, _ := b.OpenFolder(newDir); !resp.Success {
		t.Fatalf("newer folder must remain allowlisted, got %+v", resp)
	}

	countsMu.Lock()
	gotCountCalls := len(devCounts)
	countsMu.Unlock()
	if gotCountCalls != 1 {
		t.Fatalf("expected OnDevCountChanged called only once for committed scan, got %d", gotCountCalls)
	}
}
