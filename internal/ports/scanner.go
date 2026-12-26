// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package ports

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	gonet "github.com/shirou/gopsutil/v4/net"
	goprocess "github.com/shirou/gopsutil/v4/process"
)

// ScanOptions controls which sockets are returned by a Scanner.
type ScanOptions struct {
	IncludeAll bool
}

// Scanner collects active local ports and associated process metadata.
type Scanner interface {
	Scan(ctx context.Context, opts ScanOptions) ([]PortEntry, error)
}

// GopsutilScanner implements Scanner using shirou/gopsutil.
// It retains Process handles and immutable metadata across scans, invalidated on PID reuse.
type GopsutilScanner struct {
	mu       sync.Mutex
	procs    map[int32]*cachedProc
	enricher ContainerEnricher
	ops      *procOps
}

type cachedProc struct {
	proc       *goprocess.Process
	createTime int64
	name       string
	cmdline    string
	exe        string
	username   string
	hasStatic  bool
}

type procOps struct {
	connections func(ctx context.Context) ([]gonet.ConnectionStat, error)
	processes   func(ctx context.Context) ([]*goprocess.Process, error)
	newProcess  func(ctx context.Context, pid int32) (*goprocess.Process, error)
	createTime  func(ctx context.Context, p *goprocess.Process) (int64, error)
	name        func(ctx context.Context, p *goprocess.Process) (string, error)
	cmdline     func(ctx context.Context, p *goprocess.Process) (string, error)
	exe         func(ctx context.Context, p *goprocess.Process) (string, error)
	cwd         func(ctx context.Context, p *goprocess.Process) (string, error)
	username    func(ctx context.Context, p *goprocess.Process) (string, error)
	cpuPercent  func(ctx context.Context, p *goprocess.Process) (float64, error)
	memoryRSS   func(ctx context.Context, p *goprocess.Process) (uint64, error)
	ppid        func(ctx context.Context, p *goprocess.Process) (int32, error)
}

func defaultProcOps() procOps {
	return procOps{
		connections: func(ctx context.Context) ([]gonet.ConnectionStat, error) {
			return gonet.ConnectionsWithContext(ctx, "inet")
		},
		processes:  goprocess.ProcessesWithContext,
		newProcess: goprocess.NewProcessWithContext,
		createTime: func(ctx context.Context, p *goprocess.Process) (int64, error) {
			return p.CreateTimeWithContext(ctx)
		},
		name: func(ctx context.Context, p *goprocess.Process) (string, error) {
			return p.NameWithContext(ctx)
		},
		cmdline: func(ctx context.Context, p *goprocess.Process) (string, error) {
			return p.CmdlineWithContext(ctx)
		},
		exe: func(ctx context.Context, p *goprocess.Process) (string, error) {
			return p.ExeWithContext(ctx)
		},
		cwd: func(ctx context.Context, p *goprocess.Process) (string, error) {
			return p.CwdWithContext(ctx)
		},
		username: func(ctx context.Context, p *goprocess.Process) (string, error) {
			return p.UsernameWithContext(ctx)
		},
		cpuPercent: func(ctx context.Context, p *goprocess.Process) (float64, error) {
			return p.CPUPercentWithContext(ctx)
		},
		memoryRSS: func(ctx context.Context, p *goprocess.Process) (uint64, error) {
			mem, err := p.MemoryInfoWithContext(ctx)
			if err != nil || mem == nil {
				return 0, err
			}
			return mem.RSS, nil
		},
		ppid: func(ctx context.Context, p *goprocess.Process) (int32, error) {
			return p.PpidWithContext(ctx)
		},
	}
}

func (s *GopsutilScanner) getOps() procOps {
	if s.ops != nil {
		return *s.ops
	}
	return defaultProcOps()
}

// NewScanner returns a new cross-platform port scanner.
func NewScanner() *GopsutilScanner {
	return NewScannerWithEnricher(nil)
}

// NewScannerWithEnricher returns a port scanner wired with an optional container enricher.
func NewScannerWithEnricher(enricher ContainerEnricher) *GopsutilScanner {
	return &GopsutilScanner{
		procs:    make(map[int32]*cachedProc),
		enricher: enricher,
	}
}

type procMeta struct {
	name         string
	cmdline      string
	exe          string
	cwd          string
	username     string
	cpuPercent   float64
	memoryRSS    uint64
	createTime   int64
	uptime       time.Duration
	ppid         int32
	parentName   string
	childPIDs    []int32
	accessDenied bool
}

// Scan queries OS network sockets and enriches each bound port with process metadata.
func (s *GopsutilScanner) Scan(ctx context.Context, opts ScanOptions) ([]PortEntry, error) {
	ops := s.getOps()

	snapshot := s.checkoutSnapshot()
	committed := false
	defer func() {
		if !committed {
			s.restoreSnapshot(snapshot)
		}
	}()

	conns, err := ops.connections(ctx)
	if err != nil {
		return nil, fmt.Errorf("list network connections: %w", err)
	}

	// Build lightweight parent-child relationship map once per scan without reading every process name.
	childrenByPPID, procsByPID := buildProcessTreeSnapshot(ctx, ops)

	now := time.Now()
	nameMemo := make(map[int32]string)
	resolveName := func(pid int32) string {
		if pid <= 0 {
			return ""
		}
		if name, ok := nameMemo[pid]; ok {
			return name
		}
		var name string
		if p, ok := procsByPID[pid]; ok && p != nil {
			if n, err := ops.name(ctx, p); err == nil {
				name = n
			}
		}
		nameMemo[pid] = name
		return name
	}

	metaCache := make(map[int32]procMeta)
	updatedProcs := make(map[int32]*cachedProc)
	liveConnPIDs := make(map[int32]bool)
	seenSockets := make(map[string]struct{})
	entries := make([]PortEntry, 0, len(conns))

	for _, c := range conns {
		if c.Laddr.Port == 0 {
			continue
		}

		proto, ok := socketProtocol(c.Type)
		if !ok {
			continue
		}

		if c.Pid > 0 {
			liveConnPIDs[c.Pid] = true
		}

		status := normalizeSocketStatus(proto, c.Status, c.Raddr)
		if status == "CLOSED" {
			continue
		}

		if !opts.IncludeAll && status != "LISTEN" {
			continue
		}

		remote := ""
		if c.Raddr.Port > 0 && c.Raddr.IP != "" && c.Raddr.IP != "0.0.0.0" && c.Raddr.IP != "::" {
			remote = fmt.Sprintf("%s:%d", c.Raddr.IP, c.Raddr.Port)
		}

		dedupeKey := fmt.Sprintf("%s|%s|%d|%d|%s|%s", proto, c.Laddr.IP, c.Laddr.Port, c.Pid, status, remote)
		if _, dup := seenSockets[dedupeKey]; dup {
			continue
		}
		seenSockets[dedupeKey] = struct{}{}

		meta, cached := metaCache[c.Pid]
		if !cached {
			var nextCached *cachedProc
			meta, nextCached = inspectProcess(ctx, ops, c.Pid, now, snapshot[c.Pid], childrenByPPID, procsByPID, resolveName)
			metaCache[c.Pid] = meta
			if nextCached != nil {
				updatedProcs[c.Pid] = nextCached
			}
		}

		isSys, sysReason := AssessSafetyWithExe(c.Pid, meta.name, meta.exe, meta.accessDenied)
		tag, cat := Classify(c.Laddr.Port, meta.name, meta.cmdline, isSys)

		family := "IPv4"
		if strings.Contains(c.Laddr.IP, ":") {
			family = "IPv6"
		}

		entries = append(entries, PortEntry{
			Port:          c.Laddr.Port,
			Protocol:      proto,
			Family:        family,
			LocalAddr:     c.Laddr.IP,
			RemoteAddr:    remote,
			Status:        status,
			PID:           c.Pid,
			PPID:          meta.ppid,
			ParentName:    meta.parentName,
			ProcessName:   meta.name,
			Cmdline:       meta.cmdline,
			Exe:           meta.exe,
			Cwd:           meta.cwd,
			Username:      meta.username,
			CPUPercent:    meta.cpuPercent,
			MemoryRSS:     meta.memoryRSS,
			CreateTime:    meta.createTime,
			Uptime:        meta.uptime,
			ChildrenCount: len(meta.childPIDs),
			ChildPIDs:     meta.childPIDs,
			Tag:           tag,
			Category:      cat,
			IsSystem:      isSys,
			SystemReason:  sysReason,
			AccessDenied:  meta.accessDenied,
		})
	}

	var published map[ContainerPortKey]ContainerInfo
	if s.enricher != nil && hasListeningSocket(entries) {
		if p, err := s.enricher.LookupPublishedPorts(ctx); err == nil {
			published = p
		}
	}
	applyContainerEnrichment(entries, published)

	s.commitCache(snapshot, updatedProcs, liveConnPIDs)
	committed = true

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Port != entries[j].Port {
			return entries[i].Port < entries[j].Port
		}
		if entries[i].Protocol != entries[j].Protocol {
			return entries[i].Protocol < entries[j].Protocol
		}
		return entries[i].PID < entries[j].PID
	})

	return entries, nil
}

func (s *GopsutilScanner) checkoutSnapshot() map[int32]*cachedProc {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := make(map[int32]*cachedProc, len(s.procs))
	for pid, cp := range s.procs {
		if cp == nil {
			continue
		}
		clone := *cp
		snapshot[pid] = &clone
		// Check out *goprocess.Process so concurrent Scans never touch the same Process handle.
		cp.proc = nil
	}
	return snapshot
}

func (s *GopsutilScanner) restoreSnapshot(snapshot map[int32]*cachedProc) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for pid, snap := range snapshot {
		if snap == nil || snap.proc == nil {
			continue
		}
		if cur, ok := s.procs[pid]; ok && cur != nil && cur.proc == nil && cur.createTime == snap.createTime {
			cur.proc = snap.proc
		}
	}
}

func (s *GopsutilScanner) commitCache(snapshot, updatedProcs map[int32]*cachedProc, liveConnPIDs map[int32]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.procs == nil {
		s.procs = make(map[int32]*cachedProc, len(updatedProcs))
	}

	for pid, up := range updatedProcs {
		if up == nil {
			continue
		}
		cur, exists := s.procs[pid]
		if !exists || cur == nil {
			s.procs[pid] = up
			continue
		}
		if cur.createTime > 0 && up.createTime > 0 && cur.createTime > up.createTime {
			continue
		}
		if cur.createTime == up.createTime && cur.hasStatic && !up.hasStatic {
			if cur.proc == nil && up.proc != nil {
				cur.proc = up.proc
			}
			continue
		}
		s.procs[pid] = up
	}

	for pid, snap := range snapshot {
		if _, alive := updatedProcs[pid]; alive {
			continue
		}
		if liveConnPIDs[pid] {
			if cur, ok := s.procs[pid]; ok && cur != nil && cur.proc == nil && snap != nil && snap.proc != nil && cur.createTime == snap.createTime {
				cur.proc = snap.proc
			}
			continue
		}
		if cur, ok := s.procs[pid]; ok && cur != nil {
			if snap != nil && cur.createTime == snap.createTime {
				delete(s.procs, pid)
			}
		} else {
			delete(s.procs, pid)
		}
	}
}

func hasListeningSocket(entries []PortEntry) bool {
	for i := range entries {
		if entries[i].IsListening() {
			return true
		}
	}
	return false
}

func applyContainerEnrichment(entries []PortEntry, published map[ContainerPortKey]ContainerInfo) {
	if len(entries) == 0 {
		return
	}

	var normalized map[ContainerPortKey]ContainerInfo
	if len(published) > 0 {
		normalized = make(map[ContainerPortKey]ContainerInfo, len(published))
		for k, info := range published {
			nk := ContainerPortKey{
				Protocol: k.Protocol,
				Port:     k.Port,
				HostIP:   normalizeHostIP(k.HostIP),
			}
			if _, exists := normalized[nk]; !exists || k.HostIP == nk.HostIP {
				normalized[nk] = info
			}
		}
	}

	for i := range entries {
		e := &entries[i]

		if len(normalized) > 0 && isContainerRuntimeProcess(e.ProcessName) {
			if info, ok := matchPublishedContainer(normalized, e.Protocol, e.Port, e.LocalAddr); ok {
				e.ContainerID = info.ID
				e.ContainerName = info.Name
				e.ContainerImage = info.Image
				if info.Name != "" {
					e.Tag = "Docker: " + info.Name
				} else {
					e.Tag = "Docker"
				}
				e.Category = CategoryContainer
			}
		}

		if IsContainerHostName(e.ProcessName) {
			e.ContainerHost = true
		}
	}
}

func matchPublishedContainer(published map[ContainerPortKey]ContainerInfo, proto Protocol, port uint32, localAddr string) (ContainerInfo, bool) {
	addr := normalizeHostIP(localAddr)
	if info, ok := published[ContainerPortKey{Protocol: proto, Port: port, HostIP: addr}]; ok {
		return info, true
	}
	for _, wildcard := range []string{"", "0.0.0.0", "::"} {
		if wildcard == addr {
			continue
		}
		if info, ok := published[ContainerPortKey{Protocol: proto, Port: port, HostIP: wildcard}]; ok {
			return info, true
		}
	}
	return ContainerInfo{}, false
}

func normalizeHostIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if strings.HasPrefix(ip, "[") && strings.HasSuffix(ip, "]") {
		ip = ip[1 : len(ip)-1]
	}
	return ip
}

func isContainerRuntimeProcess(procName string) bool {
	base := normalizeProcName(procName)
	if base == "" {
		return false
	}
	if strings.HasPrefix(base, "com.docker.") {
		return true
	}
	switch base {
	case "docker-proxy", "wslrelay", "vpnkit", "gvproxy", "orbstack", "lima", "limactl", "colima", "podman", "rootlesskit", "dockerd":
		return true
	default:
		return false
	}
}

func inspectProcess(
	ctx context.Context,
	ops procOps,
	pid int32,
	now time.Time,
	cached *cachedProc,
	childrenByPPID map[int32][]int32,
	procsByPID map[int32]*goprocess.Process,
	resolveName func(int32) string,
) (procMeta, *cachedProc) {
	if pid <= 0 {
		return procMeta{
			name: "System Idle",
		}, nil
	}

	var p *goprocess.Process
	var ct int64
	var ctErr error

	if cached != nil {
		if cached.createTime <= 0 {
			cached = nil
		} else {
			// Probe fresh CreateTime because goprocess.Process.CreateTimeWithContext memoizes internally.
			probe := procsByPID[pid]
			if probe == nil {
				probe = &goprocess.Process{Pid: pid}
			}
			ct, ctErr = ops.createTime(ctx, probe)
			if ctErr != nil || ct != cached.createTime {
				cached = nil
			} else {
				p = cached.proc
			}
		}
	}

	if cached == nil {
		var err error
		p, err = ops.newProcess(ctx, pid)
		if err != nil {
			name := resolveName(pid)
			if name == "" {
				name = fmt.Sprintf("pid-%d", pid)
			}
			return procMeta{
				name:         name,
				accessDenied: true,
			}, nil
		}
		ct, ctErr = ops.createTime(ctx, p)
	} else if p == nil {
		// Fallback when an overlapping concurrent Scan checked out cached.proc.
		var err error
		p, err = ops.newProcess(ctx, pid)
		if err != nil {
			if treeProc := procsByPID[pid]; treeProc != nil {
				p = treeProc
			} else {
				p = &goprocess.Process{Pid: pid}
			}
		}
	}

	meta := procMeta{
		childPIDs: collectDescendantPIDs(pid, childrenByPPID),
	}

	if ctErr == nil && ct > 0 {
		meta.createTime = ct
		meta.uptime = now.Sub(time.UnixMilli(ct))
		if meta.uptime < 0 {
			meta.uptime = 0
		}
	}

	if cached != nil && cached.hasStatic && ctErr == nil && ct > 0 && ct == cached.createTime {
		meta.name = cached.name
		meta.cmdline = cached.cmdline
		meta.exe = cached.exe
		meta.username = cached.username
		meta.accessDenied = false
	} else {
		name, nameErr := ops.name(ctx, p)
		if nameErr != nil || name == "" {
			name = resolveName(pid)
		}
		emptyName := name == ""
		if name == "" {
			name = fmt.Sprintf("pid-%d", pid)
		}
		meta.name = name

		cmd, cmdErr := ops.cmdline(ctx, p)
		if cmdErr == nil {
			meta.cmdline = strings.TrimSpace(cmd)
		}

		exe, exeErr := ops.exe(ctx, p)
		if exeErr == nil {
			meta.exe = exe
		}

		if user, err := ops.username(ctx, p); err == nil {
			meta.username = user
		}

		meta.accessDenied = detectAccessDenied(ctErr, nameErr, cmdErr, exeErr, meta.cmdline, meta.exe) || (emptyName && cmdErr != nil && exeErr != nil)
	}

	if cwd, err := ops.cwd(ctx, p); err == nil {
		meta.cwd = cwd
	}
	if cpu, err := ops.cpuPercent(ctx, p); err == nil && cpu >= 0 {
		meta.cpuPercent = cpu
	}
	if rss, err := ops.memoryRSS(ctx, p); err == nil {
		meta.memoryRSS = rss
	}
	if ppid, err := ops.ppid(ctx, p); err == nil {
		meta.ppid = ppid
		meta.parentName = resolveName(ppid)
	}

	nextCached := &cachedProc{
		proc:       p,
		createTime: meta.createTime,
	}
	if meta.createTime > 0 && !meta.accessDenied {
		nextCached.name = meta.name
		nextCached.cmdline = meta.cmdline
		nextCached.exe = meta.exe
		nextCached.username = meta.username
		nextCached.hasStatic = true
	}

	return meta, nextCached
}

func normalizeSocketStatus(proto Protocol, rawStatus string, raddr gonet.Addr) string {
	status := rawStatus
	if proto == ProtoUDP && (status == "" || status == "NONE") {
		if raddr.Port == 0 && (raddr.IP == "" || raddr.IP == "0.0.0.0" || raddr.IP == "::") {
			return "LISTEN"
		}
		return "CONNECTED"
	}
	return status
}

func collectDescendantPIDs(rootPID int32, childrenByPPID map[int32][]int32) []int32 {
	if rootPID <= 0 {
		return nil
	}
	visited := map[int32]bool{rootPID: true}
	var descendants []int32

	var walk func(pid int32)
	walk = func(pid int32) {
		for _, child := range childrenByPPID[pid] {
			if child <= 0 || visited[child] {
				continue
			}
			visited[child] = true
			descendants = append(descendants, child)
			walk(child)
		}
	}

	walk(rootPID)
	return descendants
}

func detectAccessDenied(ctErr, nameErr, cmdErr, exeErr error, cmdline, exe string) bool {
	if isAccessDeniedErr(ctErr) || isAccessDeniedErr(nameErr) || isAccessDeniedErr(cmdErr) || isAccessDeniedErr(exeErr) {
		return true
	}
	if nameErr != nil && (cmdErr != nil || (cmdline == "" && exe == "")) {
		return true
	}
	return false
}

func isAccessDeniedErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) ||
		os.IsPermission(err) || errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "access is denied") ||
		strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "operation not permitted")
}

func buildProcessTreeSnapshot(ctx context.Context, ops procOps) (map[int32][]int32, map[int32]*goprocess.Process) {
	children := make(map[int32][]int32)
	procsByPID := make(map[int32]*goprocess.Process)

	all, err := ops.processes(ctx)
	if err != nil {
		return children, procsByPID
	}

	for _, p := range all {
		if p == nil {
			continue
		}
		procsByPID[p.Pid] = p
		if ppid, err := ops.ppid(ctx, p); err == nil && ppid > 0 && ppid != p.Pid {
			children[ppid] = append(children[ppid], p.Pid)
		}
	}
	return children, procsByPID
}

func socketProtocol(sockType uint32) (Protocol, bool) {
	switch sockType {
	case syscall.SOCK_STREAM:
		return ProtoTCP, true
	case syscall.SOCK_DGRAM:
		return ProtoUDP, true
	default:
		return "", false
	}
}
