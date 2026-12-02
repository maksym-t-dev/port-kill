// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"context"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/testutil"
	gonet "github.com/shirou/gopsutil/v4/net"
	goprocess "github.com/shirou/gopsutil/v4/process"
)

type stubContainerEnricher struct {
	mu     sync.Mutex
	calls  int
	ports  map[ContainerPortKey]ContainerInfo
	err    error
	onCall func()
}

func (e *stubContainerEnricher) LookupPublishedPorts(_ context.Context) (map[ContainerPortKey]ContainerInfo, error) {
	e.mu.Lock()
	e.calls++
	onCall := e.onCall
	portsMap := e.ports
	err := e.err
	e.mu.Unlock()

	if onCall != nil {
		onCall()
	}
	if err != nil {
		return nil, err
	}
	return portsMap, nil
}

func (e *stubContainerEnricher) callCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

type mockProcState struct {
	createTime int64
	ctErr      error
	name       string
	nameErr    error
	cmdline    string
	cmdErr     error
	exe        string
	exeErr     error
	cwd        string
	cwdErr     error
	username   string
	userErr    error
	cpuPercent float64
	cpuErr     error
	memoryRSS  uint64
	memErr     error
	ppid       int32
	ppidErr    error
}

type mockScannerEnv struct {
	mu          sync.Mutex
	conns       []gonet.ConnectionStat
	connErr     error
	treePIDs    []int32
	procs       map[int32]*mockProcState
	probeErrPID map[int32]error // one-shot error for CreateTimeWithContext on probe handle

	newProcessCalls map[int32]int
	createTimeCalls map[int32]int
	nameCalls       map[int32]int
	cmdlineCalls    map[int32]int
	exeCalls        map[int32]int
	usernameCalls   map[int32]int
	cwdCalls        map[int32]int
	cpuCalls        map[int32]int
	memCalls        map[int32]int
	ppidCalls       map[int32]int

	onConnections func()
	onProcesses   func()
	onName        func(pid int32)
	onCPU         func(pid int32)
}

func newMockScannerEnv() *mockScannerEnv {
	return &mockScannerEnv{
		procs:           make(map[int32]*mockProcState),
		probeErrPID:     make(map[int32]error),
		newProcessCalls: make(map[int32]int),
		createTimeCalls: make(map[int32]int),
		nameCalls:       make(map[int32]int),
		cmdlineCalls:    make(map[int32]int),
		exeCalls:        make(map[int32]int),
		usernameCalls:   make(map[int32]int),
		cwdCalls:        make(map[int32]int),
		cpuCalls:        make(map[int32]int),
		memCalls:        make(map[int32]int),
		ppidCalls:       make(map[int32]int),
	}
}

func (m *mockScannerEnv) ops() *procOps {
	return &procOps{
		connections: func(_ context.Context) ([]gonet.ConnectionStat, error) {
			m.mu.Lock()
			cb := m.onConnections
			conns := append([]gonet.ConnectionStat(nil), m.conns...)
			err := m.connErr
			m.mu.Unlock()
			if cb != nil {
				cb()
			}
			return conns, err
		},
		processes: func(_ context.Context) ([]*goprocess.Process, error) {
			m.mu.Lock()
			cb := m.onProcesses
			pids := append([]int32(nil), m.treePIDs...)
			m.mu.Unlock()
			if cb != nil {
				cb()
			}
			out := make([]*goprocess.Process, 0, len(pids))
			for _, pid := range pids {
				out = append(out, &goprocess.Process{Pid: pid})
			}
			return out, nil
		},
		newProcess: func(_ context.Context, pid int32) (*goprocess.Process, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.newProcessCalls[pid]++
			if _, ok := m.procs[pid]; !ok {
				return nil, goprocess.ErrorProcessNotRunning
			}
			return &goprocess.Process{Pid: pid}, nil
		},
		createTime: func(_ context.Context, p *goprocess.Process) (int64, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.createTimeCalls[p.Pid]++
			if err, ok := m.probeErrPID[p.Pid]; ok {
				delete(m.probeErrPID, p.Pid)
				return 0, err
			}
			st, ok := m.procs[p.Pid]
			if !ok {
				return 0, goprocess.ErrorProcessNotRunning
			}
			return st.createTime, st.ctErr
		},
		name: func(_ context.Context, p *goprocess.Process) (string, error) {
			m.mu.Lock()
			m.nameCalls[p.Pid]++
			cb := m.onName
			st, ok := m.procs[p.Pid]
			var name string
			var err error
			if !ok {
				err = goprocess.ErrorProcessNotRunning
			} else {
				name, err = st.name, st.nameErr
			}
			m.mu.Unlock()
			if cb != nil {
				cb(p.Pid)
			}
			return name, err
		},
		cmdline: func(_ context.Context, p *goprocess.Process) (string, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.cmdlineCalls[p.Pid]++
			st, ok := m.procs[p.Pid]
			if !ok {
				return "", goprocess.ErrorProcessNotRunning
			}
			return st.cmdline, st.cmdErr
		},
		exe: func(_ context.Context, p *goprocess.Process) (string, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.exeCalls[p.Pid]++
			st, ok := m.procs[p.Pid]
			if !ok {
				return "", goprocess.ErrorProcessNotRunning
			}
			return st.exe, st.exeErr
		},
		cwd: func(_ context.Context, p *goprocess.Process) (string, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.cwdCalls[p.Pid]++
			st, ok := m.procs[p.Pid]
			if !ok {
				return "", goprocess.ErrorProcessNotRunning
			}
			return st.cwd, st.cwdErr
		},
		username: func(_ context.Context, p *goprocess.Process) (string, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.usernameCalls[p.Pid]++
			st, ok := m.procs[p.Pid]
			if !ok {
				return "", goprocess.ErrorProcessNotRunning
			}
			return st.username, st.userErr
		},
		cpuPercent: func(_ context.Context, p *goprocess.Process) (float64, error) {
			m.mu.Lock()
			m.cpuCalls[p.Pid]++
			cb := m.onCPU
			st, ok := m.procs[p.Pid]
			var cpu float64
			var err error
			if !ok {
				err = goprocess.ErrorProcessNotRunning
			} else {
				cpu, err = st.cpuPercent, st.cpuErr
			}
			m.mu.Unlock()
			if cb != nil {
				cb(p.Pid)
			}
			return cpu, err
		},
		memoryRSS: func(_ context.Context, p *goprocess.Process) (uint64, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.memCalls[p.Pid]++
			st, ok := m.procs[p.Pid]
			if !ok {
				return 0, goprocess.ErrorProcessNotRunning
			}
			return st.memoryRSS, st.memErr
		},
		ppid: func(_ context.Context, p *goprocess.Process) (int32, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.ppidCalls[p.Pid]++
			st, ok := m.procs[p.Pid]
			if !ok {
				return 0, goprocess.ErrorProcessNotRunning
			}
			return st.ppid, st.ppidErr
		},
	}
}

func TestApplyContainerEnrichment(t *testing.T) {
	exactInfo := ContainerInfo{ID: "c-exact", Name: "pg-primary", Image: "postgres:16"}
	wildcardV4Info := ContainerInfo{ID: "c-v4", Name: "redis-cache", Image: "redis:7-alpine"}
	wildcardEmptyInfo := ContainerInfo{ID: "c-empty", Name: "api-gw", Image: "nginx:1.27"}
	wildcardV6BracketInfo := ContainerInfo{ID: "c-v6", Name: "minio-s3", Image: "minio/minio:latest"}

	published := map[ContainerPortKey]ContainerInfo{
		{Protocol: ProtoTCP, Port: 5432, HostIP: "127.0.0.1"}: exactInfo,
		{Protocol: ProtoTCP, Port: 5432, HostIP: "0.0.0.0"}:   {ID: "c-wild", Name: "pg-wildcard", Image: "postgres:15"},
		{Protocol: ProtoTCP, Port: 6379, HostIP: "0.0.0.0"}:   wildcardV4Info,
		{Protocol: ProtoTCP, Port: 8080, HostIP: ""}:          wildcardEmptyInfo,
		{Protocol: ProtoTCP, Port: 9000, HostIP: "[::]"}:      wildcardV6BracketInfo,
		{Protocol: ProtoTCP, Port: 3000, HostIP: "127.0.0.1"}: {ID: "c-web", Name: "web-app", Image: "node:20"},
		{Protocol: ProtoUDP, Port: 5353, HostIP: "::"}:        {ID: "c-dns", Name: "coredns", Image: "coredns/coredns"},
	}

	t.Run("exact IP wins over wildcard", func(t *testing.T) {
		entries := []PortEntry{
			{
				Port:        5432,
				Protocol:    ProtoTCP,
				LocalAddr:   "127.0.0.1",
				ProcessName: "com.docker.backend.exe",
				Category:    CategoryContainer,
				IsSystem:    false,
			},
		}
		applyContainerEnrichment(entries, published)
		e := entries[0]
		if e.ContainerID != exactInfo.ID || e.ContainerName != exactInfo.Name || e.ContainerImage != exactInfo.Image {
			t.Fatalf("expected exact container %+v, got ID=%q Name=%q Image=%q", exactInfo, e.ContainerID, e.ContainerName, e.ContainerImage)
		}
		if e.Tag != "Docker: pg-primary" {
			t.Fatalf("Tag = %q, want %q", e.Tag, "Docker: pg-primary")
		}
		if e.Category != CategoryContainer {
			t.Fatalf("Category = %q, want %q", e.Category, CategoryContainer)
		}
		if !e.ContainerHost || e.IsSystem {
			t.Fatalf("expected ContainerHost=true and IsSystem=false, got ContainerHost=%v IsSystem=%v", e.ContainerHost, e.IsSystem)
		}
	})

	t.Run("wildcard fallbacks including bracketed [::] normalization", func(t *testing.T) {
		entries := []PortEntry{
			{Port: 6379, Protocol: ProtoTCP, LocalAddr: "127.0.0.1", ProcessName: "wslrelay.exe"},
			{Port: 8080, Protocol: ProtoTCP, LocalAddr: "192.168.1.10", ProcessName: "docker-proxy"},
			{Port: 9000, Protocol: ProtoTCP, LocalAddr: "::1", ProcessName: "gvproxy"},
			{Port: 9000, Protocol: ProtoTCP, LocalAddr: "[::]", ProcessName: "orbstack"},
			{Port: 5353, Protocol: ProtoUDP, LocalAddr: "::", ProcessName: "vpnkit"},
		}
		applyContainerEnrichment(entries, published)

		if entries[0].ContainerID != wildcardV4Info.ID || !entries[0].ContainerHost || entries[0].IsSystem {
			t.Fatalf("unexpected wslrelay entry: %+v", entries[0])
		}
		if entries[1].ContainerID != wildcardEmptyInfo.ID || entries[1].Tag != "Docker: api-gw" || entries[1].ContainerHost {
			t.Fatalf("unexpected docker-proxy entry (must not mark ContainerHost): %+v", entries[1])
		}
		if entries[2].ContainerID != wildcardV6BracketInfo.ID || !entries[2].ContainerHost || entries[2].Category != CategoryContainer {
			t.Fatalf("unexpected gvproxy ::1 -> [::] entry: %+v", entries[2])
		}
		if entries[3].ContainerID != wildcardV6BracketInfo.ID || !entries[3].ContainerHost || entries[3].Tag != "Docker: minio-s3" {
			t.Fatalf("unexpected orbstack [::] entry: %+v", entries[3])
		}
		if entries[4].ContainerName != "coredns" || entries[4].Tag != "Docker: coredns" || entries[4].ContainerHost {
			t.Fatalf("unexpected vpnkit UDP entry: %+v", entries[4])
		}
	})

	t.Run("all shared container host daemons get ContainerHost without IsSystem", func(t *testing.T) {
		hostDaemons := []string{
			"com.docker.backend.exe",
			"com.docker.vpnkit.exe",
			"wslrelay.exe",
			"dockerd",
			"orbstack",
			"gvproxy",
			"lima",
			"colima",
			"rootlesskit",
		}
		entries := make([]PortEntry, len(hostDaemons))
		for i, name := range hostDaemons {
			entries[i] = PortEntry{
				Port:        uint32(10000 + i),
				Protocol:    ProtoTCP,
				LocalAddr:   "127.0.0.1",
				ProcessName: name,
				Category:    CategoryContainer,
				IsSystem:    false,
			}
		}
		applyContainerEnrichment(entries, nil)
		for i, e := range entries {
			if !e.ContainerHost {
				t.Errorf("%s: expected ContainerHost=true when Category==CategoryContainer", hostDaemons[i])
			}
			if e.IsSystem {
				t.Errorf("%s: expected IsSystem=false", hostDaemons[i])
			}
		}
	})

	t.Run("non-container process is never overwritten", func(t *testing.T) {
		entries := []PortEntry{
			{
				Port:        3000,
				Protocol:    ProtoTCP,
				LocalAddr:   "127.0.0.1",
				ProcessName: "node.exe",
				Tag:         "Next.js",
				Category:    CategoryWeb,
			},
			{
				Port:        5432,
				Protocol:    ProtoTCP,
				LocalAddr:   "127.0.0.1",
				ProcessName: "postgres.exe",
				Tag:         "Postgres",
				Category:    CategoryDB,
			},
		}
		applyContainerEnrichment(entries, published)
		for _, e := range entries {
			if e.ContainerID != "" || e.ContainerName != "" || e.ContainerImage != "" || e.ContainerHost {
				t.Fatalf("non-container process should not be modified: %+v", e)
			}
		}
		if entries[0].Tag != "Next.js" || entries[0].Category != CategoryWeb {
			t.Fatalf("node.exe tag/category altered: %+v", entries[0])
		}
		if entries[1].Tag != "Postgres" || entries[1].Category != CategoryDB {
			t.Fatalf("postgres.exe tag/category altered: %+v", entries[1])
		}
	})

	t.Run("protocol and non-wildcard IP mismatch do not enrich", func(t *testing.T) {
		entries := []PortEntry{
			{Port: 5432, Protocol: ProtoUDP, LocalAddr: "127.0.0.1", ProcessName: "docker-proxy"},
			{Port: 3000, Protocol: ProtoTCP, LocalAddr: "192.168.1.99", ProcessName: "docker-proxy"},
		}
		applyContainerEnrichment(entries, published)
		for _, e := range entries {
			if e.ContainerID != "" || e.ContainerName != "" || e.Tag != "" {
				t.Fatalf("expected no match, got %+v", e)
			}
		}
	})
}

func TestPortEntryMatchesQueryContainerFields(t *testing.T) {
	entry := PortEntry{
		Port:           5432,
		PID:            4200,
		ProcessName:    "com.docker.backend.exe",
		Tag:            "Docker: my-postgres",
		LocalAddr:      "127.0.0.1",
		ContainerName:  "my-postgres-dev",
		ContainerImage: "postgres:16-alpine",
	}

	for _, q := range []string{"my-postgres-dev", "POSTGRES-DEV", "  alpine  ", "postgres:16"} {
		if !entry.MatchesQuery(q) {
			t.Errorf("expected MatchesQuery(%q) to be true", q)
		}
	}
	for _, q := range []string{"redis", "mongo:7"} {
		if entry.MatchesQuery(q) {
			t.Errorf("expected MatchesQuery(%q) to be false", q)
		}
	}
}

func TestGopsutilScannerCacheAndPIDReuse(t *testing.T) {
	ctx := context.Background()

	t.Run("reuses static cache on unchanged CreateTime and refreshes dynamic fields", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(100)
		ppid := testutil.SafePID(101)
		child1 := testutil.SafePID(102)
		child2 := testutil.SafePID(103)
		ct := time.Now().Add(-30 * time.Second).UnixMilli()

		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 3000}},
		}
		env.treePIDs = []int32{ppid, pid, child1}
		env.procs[ppid] = &mockProcState{createTime: ct - 1000, name: "bash"}
		env.procs[pid] = &mockProcState{
			createTime: ct,
			name:       "node.exe",
			cmdline:    "node server.js",
			exe:        `C:\nodejs\node.exe`,
			cwd:        `D:\app1`,
			username:   "alice",
			cpuPercent: 1.5,
			memoryRSS:  1024,
			ppid:       ppid,
		}
		env.procs[child1] = &mockProcState{createTime: ct + 100, name: "worker", ppid: pid}

		scanner := NewScanner()
		scanner.ops = env.ops()

		entries1, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("first Scan failed: %v", err)
		}
		if len(entries1) != 1 {
			t.Fatalf("expected 1 entry, got %d", len(entries1))
		}
		firstProcPtr := scanner.procs[pid].proc
		if firstProcPtr == nil || !scanner.procs[pid].hasStatic {
			t.Fatalf("expected cached proc with hasStatic=true, got %+v", scanner.procs[pid])
		}
		if entries1[0].ChildrenCount != 1 || entries1[0].MemoryRSS != 1024 || entries1[0].CPUPercent != 1.5 {
			t.Fatalf("unexpected initial dynamic fields: %+v", entries1[0])
		}

		// Update dynamic fields and add a second child process while keeping CreateTime identical.
		time.Sleep(15 * time.Millisecond)
		env.mu.Lock()
		env.treePIDs = []int32{ppid, pid, child1, child2}
		env.procs[child2] = &mockProcState{createTime: ct + 200, name: "worker2", ppid: pid}
		env.procs[pid].cpuPercent = 14.25
		env.procs[pid].memoryRSS = 4096
		env.procs[pid].cwd = `D:\app2`
		// Even if OS process name changed in mock, static cache must keep original cached values without re-querying.
		env.mu.Unlock()

		entries2, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("second Scan failed: %v", err)
		}
		if len(entries2) != 1 {
			t.Fatalf("expected 1 entry, got %d", len(entries2))
		}

		if env.newProcessCalls[pid] != 1 {
			t.Fatalf("expected newProcess to be called once, got %d", env.newProcessCalls[pid])
		}
		if env.nameCalls[pid] != 1 || env.cmdlineCalls[pid] != 1 || env.exeCalls[pid] != 1 || env.usernameCalls[pid] != 1 {
			t.Fatalf("static metadata must not be re-queried on cache hit: name=%d cmd=%d exe=%d user=%d",
				env.nameCalls[pid], env.cmdlineCalls[pid], env.exeCalls[pid], env.usernameCalls[pid])
		}
		if env.cpuCalls[pid] != 2 || env.memCalls[pid] != 2 || env.cwdCalls[pid] != 2 || env.ppidCalls[pid] < 2 {
			t.Fatalf("dynamic metadata must be refreshed on every scan: cpu=%d mem=%d cwd=%d ppid=%d",
				env.cpuCalls[pid], env.memCalls[pid], env.cwdCalls[pid], env.ppidCalls[pid])
		}
		if scanner.procs[pid].proc != firstProcPtr {
			t.Fatal("expected the same *goprocess.Process pointer to be retained across scans")
		}

		e2 := entries2[0]
		if e2.ProcessName != "node.exe" || e2.Cmdline != "node server.js" || e2.Exe != `C:\nodejs\node.exe` || e2.Username != "alice" {
			t.Fatalf("static fields mismatch: %+v", e2)
		}
		if e2.CPUPercent != 14.25 || e2.MemoryRSS != 4096 || e2.Cwd != `D:\app2` || e2.ChildrenCount != 2 || len(e2.ChildPIDs) != 2 {
			t.Fatalf("dynamic fields not updated: %+v", e2)
		}
		if e2.Uptime <= entries1[0].Uptime {
			t.Fatalf("expected Uptime to advance on second scan: first=%v second=%v", entries1[0].Uptime, e2.Uptime)
		}
	})

	t.Run("PID reuse resets cache and recreates Process on CreateTime change", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(104)
		ct1 := time.Now().Add(-20 * time.Second).UnixMilli()
		ct2 := time.Now().Add(-2 * time.Second).UnixMilli()

		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 8000}},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{
			createTime: ct1,
			name:       "node.exe",
			cmdline:    "node api.js",
			exe:        "/usr/bin/node",
			username:   "alice",
		}

		scanner := NewScanner()
		scanner.ops = env.ops()

		entries1, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("first Scan failed: %v", err)
		}
		proc1 := scanner.procs[pid].proc
		if entries1[0].ProcessName != "node.exe" {
			t.Fatalf("expected node.exe, got %q", entries1[0].ProcessName)
		}

		// Simulate OS reusing the same PID for a different process.
		env.mu.Lock()
		env.procs[pid] = &mockProcState{
			createTime: ct2,
			name:       "python.exe",
			cmdline:    "python -m uvicorn main:app",
			exe:        "/usr/bin/python3",
			username:   "bob",
			cpuPercent: 9.0,
			memoryRSS:  8192,
		}
		env.mu.Unlock()

		entries2, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("second Scan failed: %v", err)
		}
		proc2 := scanner.procs[pid].proc

		if env.newProcessCalls[pid] != 2 {
			t.Fatalf("expected Process to be recreated (newProcessCalls=2), got %d", env.newProcessCalls[pid])
		}
		if proc2 == proc1 {
			t.Fatal("expected a new *goprocess.Process pointer after PID reuse")
		}
		if env.nameCalls[pid] != 2 || env.cmdlineCalls[pid] != 2 || env.exeCalls[pid] != 2 || env.usernameCalls[pid] != 2 {
			t.Fatalf("expected static metadata to be re-read after PID reuse: name=%d cmd=%d exe=%d user=%d",
				env.nameCalls[pid], env.cmdlineCalls[pid], env.exeCalls[pid], env.usernameCalls[pid])
		}

		e2 := entries2[0]
		if e2.ProcessName != "python.exe" || e2.Cmdline != "python -m uvicorn main:app" || e2.Exe != "/usr/bin/python3" || e2.Username != "bob" || e2.CreateTime != ct2 {
			t.Fatalf("expected updated reused process metadata, got %+v", e2)
		}
		if e2.Tag != "Uvicorn" || e2.Category != CategoryWeb {
			t.Fatalf("expected re-classified tag/category Uvicorn/web, got %q/%q", e2.Tag, e2.Category)
		}
	})

	t.Run("CreateTime error on probe invalidates cache and recreates Process", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(105)
		ct1 := time.Now().Add(-10 * time.Second).UnixMilli()
		ct2 := time.Now().Add(-1 * time.Second).UnixMilli()

		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 8080}},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{createTime: ct1, name: "node.exe", cmdline: "node old.js"}

		scanner := NewScanner()
		scanner.ops = env.ops()

		if _, err := scanner.Scan(ctx, ScanOptions{}); err != nil {
			t.Fatalf("first Scan failed: %v", err)
		}
		proc1 := scanner.procs[pid].proc

		env.mu.Lock()
		env.probeErrPID[pid] = errors.New("process exited")
		env.procs[pid] = &mockProcState{createTime: ct2, name: "caddy", cmdline: "caddy run"}
		env.mu.Unlock()

		entries2, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("second Scan failed: %v", err)
		}
		if env.newProcessCalls[pid] != 2 || scanner.procs[pid].proc == proc1 {
			t.Fatalf("expected Process recreation on CreateTime error, newProcessCalls=%d", env.newProcessCalls[pid])
		}
		if entries2[0].ProcessName != "caddy" || entries2[0].CreateTime != ct2 {
			t.Fatalf("expected fresh metadata after CreateTime error, got %+v", entries2[0])
		}
	})

	t.Run("createTime == 0 does not cache static metadata", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(106)
		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 4000}},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{
			createTime: 0,
			name:       "my-daemon",
			cmdline:    "my-daemon --serve",
			exe:        "/usr/local/bin/my-daemon",
			username:   "svc",
		}

		scanner := NewScanner()
		scanner.ops = env.ops()

		if _, err := scanner.Scan(ctx, ScanOptions{}); err != nil {
			t.Fatalf("first Scan failed: %v", err)
		}
		if scanner.procs[pid].hasStatic {
			t.Fatal("expected hasStatic=false when createTime == 0")
		}
		if _, err := scanner.Scan(ctx, ScanOptions{}); err != nil {
			t.Fatalf("second Scan failed: %v", err)
		}
		if env.newProcessCalls[pid] != 2 {
			t.Fatalf("expected newProcess to be re-invoked when createTime==0, got %d", env.newProcessCalls[pid])
		}
		if env.nameCalls[pid] != 2 || env.cmdlineCalls[pid] != 2 || env.exeCalls[pid] != 2 || env.usernameCalls[pid] != 2 {
			t.Fatalf("expected static fields not to be cached when createTime==0: name=%d cmd=%d exe=%d user=%d",
				env.nameCalls[pid], env.cmdlineCalls[pid], env.exeCalls[pid], env.usernameCalls[pid])
		}
	})

	t.Run("retains cached PID when non-listening connection remains active under IncludeAll=false", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(107)
		ct := time.Now().Add(-15 * time.Second).UnixMilli()
		env.conns = []gonet.ConnectionStat{
			{
				Type:   syscall.SOCK_STREAM,
				Status: "ESTABLISHED",
				Pid:    pid,
				Laddr:  gonet.Addr{IP: "127.0.0.1", Port: 51000},
				Raddr:  gonet.Addr{IP: "127.0.0.1", Port: 5432},
			},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{createTime: ct, name: "node.exe", cmdline: "node worker.js"}

		scanner := NewScanner()
		scanner.ops = env.ops()

		if _, err := scanner.Scan(ctx, ScanOptions{IncludeAll: true}); err != nil {
			t.Fatalf("IncludeAll=true Scan failed: %v", err)
		}
		if scanner.procs[pid] == nil || !scanner.procs[pid].hasStatic {
			t.Fatalf("expected pid in cache after IncludeAll=true")
		}

		// Subsequent listen-only scan skips ESTABLISHED socket in output,
		// but liveConnPIDs retains cache without pruning.
		entries, err := scanner.Scan(ctx, ScanOptions{IncludeAll: false})
		if err != nil {
			t.Fatalf("IncludeAll=false Scan failed: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("expected 0 listening entries, got %d", len(entries))
		}
		if scanner.procs[pid] == nil || scanner.procs[pid].proc == nil {
			t.Fatalf("expected established PID to remain cached across listen-only scan")
		}
	})

	t.Run("accessDenied == true does not cache static metadata", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(108)
		ct := time.Now().Add(-5 * time.Second).UnixMilli()
		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 4001}},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{
			createTime: ct,
			name:       "elevated-svc",
			cmdErr:     os.ErrPermission,
			exeErr:     os.ErrPermission,
			userErr:    os.ErrPermission,
		}

		scanner := NewScanner()
		scanner.ops = env.ops()

		entries1, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("first Scan failed: %v", err)
		}
		if !entries1[0].AccessDenied || scanner.procs[pid].hasStatic {
			t.Fatalf("expected AccessDenied=true and hasStatic=false, got accessDenied=%v hasStatic=%v",
				entries1[0].AccessDenied, scanner.procs[pid].hasStatic)
		}

		// Simulate permissions succeeding on Scan 2: must re-read static metadata and then cache it.
		env.mu.Lock()
		env.procs[pid].cmdErr = nil
		env.procs[pid].cmdline = "elevated-svc --port 4001"
		env.procs[pid].exeErr = nil
		env.procs[pid].exe = "/opt/elevated-svc"
		env.procs[pid].userErr = nil
		env.procs[pid].username = "root"
		env.mu.Unlock()

		entries2, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("second Scan failed: %v", err)
		}
		if entries2[0].AccessDenied || !scanner.procs[pid].hasStatic {
			t.Fatalf("expected AccessDenied=false and hasStatic=true after permission recovery")
		}
		if env.nameCalls[pid] != 2 || env.cmdlineCalls[pid] != 2 || env.exeCalls[pid] != 2 || env.usernameCalls[pid] != 2 {
			t.Fatalf("expected re-query after accessDenied on scan 1: name=%d cmd=%d exe=%d user=%d",
				env.nameCalls[pid], env.cmdlineCalls[pid], env.exeCalls[pid], env.usernameCalls[pid])
		}

		// Scan 3 should now hit the static cache.
		if _, err := scanner.Scan(ctx, ScanOptions{}); err != nil {
			t.Fatalf("third Scan failed: %v", err)
		}
		if env.nameCalls[pid] != 2 || env.cmdlineCalls[pid] != 2 || env.exeCalls[pid] != 2 || env.usernameCalls[pid] != 2 {
			t.Fatalf("expected static cache hit on scan 3, got name=%d cmd=%d exe=%d user=%d",
				env.nameCalls[pid], env.cmdlineCalls[pid], env.exeCalls[pid], env.usernameCalls[pid])
		}
	})

	t.Run("prunes exited PIDs from cache", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(109)
		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 4002}},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{createTime: 1000, name: "temp-proc"}

		scanner := NewScanner()
		scanner.ops = env.ops()

		if _, err := scanner.Scan(ctx, ScanOptions{}); err != nil {
			t.Fatalf("first Scan failed: %v", err)
		}
		if _, ok := scanner.procs[pid]; !ok {
			t.Fatal("expected pid in cache after first scan")
		}

		env.mu.Lock()
		env.conns = nil
		env.treePIDs = nil
		delete(env.procs, pid)
		env.mu.Unlock()

		if _, err := scanner.Scan(ctx, ScanOptions{}); err != nil {
			t.Fatalf("second Scan failed: %v", err)
		}
		if _, ok := scanner.procs[pid]; ok {
			t.Fatal("expected exited pid to be pruned from cache")
		}
	})
}

func TestGopsutilScannerLazyProcessTreeNames(t *testing.T) {
	env := newMockScannerEnv()
	parentPID := testutil.SafePID(120)
	socketPID := testutil.SafePID(121)
	worker1PID := testutil.SafePID(122)
	worker2PID := testutil.SafePID(123)

	env.procs[parentPID] = &mockProcState{createTime: 100, name: "systemd", ppid: 1}
	env.procs[socketPID] = &mockProcState{createTime: 200, name: "node.exe", cmdline: "node app.js", ppid: parentPID}
	env.procs[worker1PID] = &mockProcState{createTime: 201, name: "worker-1", ppid: socketPID}
	env.procs[worker2PID] = &mockProcState{createTime: 202, name: "worker-2", ppid: socketPID}

	env.treePIDs = []int32{parentPID, socketPID, worker1PID, worker2PID}
	for i := int32(0); i < 200; i++ {
		bgPID := testutil.SafePID(200 + i)
		env.procs[bgPID] = &mockProcState{createTime: 50, name: "bg-service", ppid: 1}
		env.treePIDs = append(env.treePIDs, bgPID)
	}

	// Two sockets for the same PID should also reuse memoized parent name lookup.
	env.conns = []gonet.ConnectionStat{
		{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: socketPID, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 3000}},
		{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: socketPID, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 3001}},
	}

	scanner := NewScanner()
	scanner.ops = env.ops()

	entries, err := scanner.Scan(context.Background(), ScanOptions{})
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	for _, e := range entries {
		if e.ParentName != "systemd" || e.ChildrenCount != 2 || len(e.ChildPIDs) != 2 {
			t.Fatalf("unexpected tree metadata on entry: %+v", e)
		}
	}

	for i := int32(0); i < 200; i++ {
		bgPID := testutil.SafePID(200 + i)
		if env.nameCalls[bgPID] != 0 {
			t.Fatalf("NameWithContext must not be called for background PID %d, got %d calls", bgPID, env.nameCalls[bgPID])
		}
		if env.ppidCalls[bgPID] != 1 {
			t.Fatalf("expected PpidWithContext to run once for background PID %d, got %d", bgPID, env.ppidCalls[bgPID])
		}
	}
	if env.nameCalls[parentPID] != 1 {
		t.Fatalf("expected lazy resolveName to call NameWithContext once for parentPID, got %d", env.nameCalls[parentPID])
	}
}

func TestGopsutilScannerEnricherWiring(t *testing.T) {
	ctx := context.Background()

	t.Run("enriches listening sockets via ContainerEnricher", func(t *testing.T) {
		env := newMockScannerEnv()
		dockerPID := testutil.SafePID(130)
		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: dockerPID, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 5432}},
		}
		env.treePIDs = []int32{dockerPID}
		env.procs[dockerPID] = &mockProcState{createTime: 1000, name: "com.docker.backend.exe"}

		enricher := &stubContainerEnricher{
			ports: map[ContainerPortKey]ContainerInfo{
				{Protocol: ProtoTCP, Port: 5432, HostIP: "0.0.0.0"}: {
					ID:    "cid-1",
					Name:  "db-main",
					Image: "postgres:16",
				},
			},
		}

		scanner := NewScannerWithEnricher(enricher)
		scanner.ops = env.ops()

		entries, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if enricher.callCount() != 1 {
			t.Fatalf("expected LookupPublishedPorts to be called once, got %d", enricher.callCount())
		}
		if len(entries) != 1 {
			t.Fatalf("expected 1 entry, got %d", len(entries))
		}
		e := entries[0]
		if e.ContainerID != "cid-1" || e.ContainerName != "db-main" || e.ContainerImage != "postgres:16" {
			t.Fatalf("expected container metadata, got %+v", e)
		}
		if e.Tag != "Docker: db-main" || e.Category != CategoryContainer || !e.ContainerHost || e.IsSystem {
			t.Fatalf("unexpected enriched fields: %+v", e)
		}
	})

	t.Run("skips LookupPublishedPorts when no listening sockets exist", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(131)
		env.conns = []gonet.ConnectionStat{
			{
				Type:   syscall.SOCK_STREAM,
				Status: "ESTABLISHED",
				Pid:    pid,
				Laddr:  gonet.Addr{IP: "127.0.0.1", Port: 50000},
				Raddr:  gonet.Addr{IP: "127.0.0.1", Port: 5432},
			},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{createTime: 1000, name: "com.docker.backend.exe"}

		enricher := &stubContainerEnricher{
			ports: map[ContainerPortKey]ContainerInfo{
				{Protocol: ProtoTCP, Port: 5432, HostIP: "0.0.0.0"}: {ID: "x", Name: "y"},
			},
		}

		scanner := NewScannerWithEnricher(enricher)
		scanner.ops = env.ops()

		entries, err := scanner.Scan(ctx, ScanOptions{IncludeAll: true})
		if err != nil {
			t.Fatalf("Scan failed: %v", err)
		}
		if enricher.callCount() != 0 {
			t.Fatalf("expected LookupPublishedPorts not to be called without listening sockets, got %d", enricher.callCount())
		}
		if len(entries) != 1 || !entries[0].ContainerHost || entries[0].IsSystem {
			t.Fatalf("expected ContainerHost=true and IsSystem=false for com.docker.backend.exe, got %+v", entries)
		}
	})

	t.Run("graceful degradation when LookupPublishedPorts returns error", func(t *testing.T) {
		env := newMockScannerEnv()
		pid := testutil.SafePID(132)
		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 5432}},
		}
		env.treePIDs = []int32{pid}
		env.procs[pid] = &mockProcState{createTime: 1000, name: "wslrelay.exe"}

		enricher := &stubContainerEnricher{
			err: errors.New("docker daemon unavailable"),
		}

		scanner := NewScannerWithEnricher(enricher)
		scanner.ops = env.ops()

		entries, err := scanner.Scan(ctx, ScanOptions{})
		if err != nil {
			t.Fatalf("expected Scan to succeed despite enricher error, got %v", err)
		}
		if len(entries) != 1 {
			t.Fatalf("expected 1 entry, got %d", len(entries))
		}
		e := entries[0]
		if e.ContainerID != "" || e.ContainerName != "" {
			t.Fatalf("expected empty container fields on enricher error, got %+v", e)
		}
		if !e.ContainerHost || e.IsSystem || e.Category != CategoryContainer {
			t.Fatalf("expected wslrelay.exe to keep ContainerHost=true, IsSystem=false, CategoryContainer: %+v", e)
		}
	})
}

func TestGopsutilScannerDoesNotHoldLockDuringSyscalls(t *testing.T) {
	env := newMockScannerEnv()
	pid := testutil.SafePID(133)
	env.conns = []gonet.ConnectionStat{
		{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 9090}},
	}
	env.treePIDs = []int32{pid}
	env.procs[pid] = &mockProcState{createTime: 1000, name: "docker-proxy"}

	var scanner *GopsutilScanner
	assertUnlocked := func(phase string) {
		if !scanner.mu.TryLock() {
			t.Errorf("scanner.mu was held during %s", phase)
			return
		}
		scanner.mu.Unlock()
	}

	env.onConnections = func() { assertUnlocked("connections") }
	env.onProcesses = func() { assertUnlocked("processes") }
	env.onName = func(_ int32) { assertUnlocked("name") }
	env.onCPU = func(_ int32) { assertUnlocked("cpuPercent") }

	enricher := &stubContainerEnricher{
		onCall: func() { assertUnlocked("LookupPublishedPorts") },
		ports: map[ContainerPortKey]ContainerInfo{
			{Protocol: ProtoTCP, Port: 9090, HostIP: "0.0.0.0"}: {ID: "c1", Name: "prom", Image: "prom/prometheus"},
		},
	}

	scanner = NewScannerWithEnricher(enricher)
	scanner.ops = env.ops()

	if _, err := scanner.Scan(context.Background(), ScanOptions{}); err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
}

func TestGopsutilScannerConcurrentScans(t *testing.T) {
	t.Run("concurrent mocked scans with overlapping cache and PID reuse", func(t *testing.T) {
		env := newMockScannerEnv()
		pid1 := testutil.SafePID(140)
		pid2 := testutil.SafePID(141)
		baseCT := time.Now().Add(-10 * time.Second).UnixMilli()
		env.conns = []gonet.ConnectionStat{
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid1, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 3000}},
			{Type: syscall.SOCK_STREAM, Status: "LISTEN", Pid: pid2, Laddr: gonet.Addr{IP: "127.0.0.1", Port: 5432}},
		}
		env.treePIDs = []int32{pid1, pid2}
		env.procs[pid1] = &mockProcState{createTime: baseCT, name: "node.exe", cmdline: "node app.js", cpuPercent: 2.0, memoryRSS: 100}
		env.procs[pid2] = &mockProcState{createTime: baseCT, name: "com.docker.backend.exe", cpuPercent: 5.0, memoryRSS: 200}

		enricher := &stubContainerEnricher{
			ports: map[ContainerPortKey]ContainerInfo{
				{Protocol: ProtoTCP, Port: 5432, HostIP: "0.0.0.0"}: {ID: "pg1", Name: "pg", Image: "postgres:16"},
			},
		}

		scanner := NewScannerWithEnricher(enricher)
		scanner.ops = env.ops()

		// Prime cache so subsequent concurrent scans exercise shared snapshot checkout.
		if _, err := scanner.Scan(context.Background(), ScanOptions{}); err != nil {
			t.Fatalf("warmup Scan failed: %v", err)
		}

		var errCount atomic.Int32
		var wg sync.WaitGroup
		start := make(chan struct{})

		for g := 0; g < 2; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				<-start
				for iter := 0; iter < 25; iter++ {
					if id == 0 && iter == 10 {
						env.mu.Lock()
						env.procs[pid1].createTime = baseCT + 5000
						env.procs[pid1].name = "bun.exe"
						env.procs[pid1].cmdline = "bun run server.ts"
						env.mu.Unlock()
					}
					entries, err := scanner.Scan(context.Background(), ScanOptions{})
					if err != nil {
						errCount.Add(1)
						return
					}
					if len(entries) != 2 {
						errCount.Add(1)
						return
					}
				}
			}(g)
		}

		close(start)
		wg.Wait()

		if errCount.Load() != 0 {
			t.Fatalf("concurrent Scans encountered %d errors/unexpected entry counts", errCount.Load())
		}
		if scanner.procs[pid1] == nil || scanner.procs[pid1].proc == nil {
			t.Fatalf("expected pid %d cache entry to be intact after concurrent scans: %+v", pid1, scanner.procs[pid1])
		}
	})

	t.Run("concurrent real NewScanner Scans in two goroutines", func(t *testing.T) {
		scanner := NewScanner()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var wg sync.WaitGroup
		errs := make(chan error, 2)
		start := make(chan struct{})

		for g := 0; g < 2; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				for i := 0; i < 2; i++ {
					if _, err := scanner.Scan(ctx, ScanOptions{IncludeAll: false}); err != nil {
						errs <- err
						return
					}
				}
			}()
		}

		close(start)
		wg.Wait()
		close(errs)

		for err := range errs {
			t.Fatalf("concurrent real Scan failed: %v", err)
		}
	})
}
