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
// It retains Process handles across scans so CPU% deltas stay accurate.
type GopsutilScanner struct {
	mu    sync.Mutex
	procs map[int32]*goprocess.Process
}

// NewScanner returns a new cross-platform port scanner.
func NewScanner() *GopsutilScanner {
	return &GopsutilScanner{
		procs: make(map[int32]*goprocess.Process),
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
	conns, err := gonet.ConnectionsWithContext(ctx, "inet")
	if err != nil {
		return nil, fmt.Errorf("list network connections: %w", err)
	}

	// Build lightweight parent-child relationship map once per scan.
	childrenByPPID, namesByPID := buildProcessTreeSnapshot(ctx)

	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	metaCache := make(map[int32]procMeta)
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

		status := normalizeSocketStatus(proto, c.Status, c.Raddr)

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
			meta = s.inspectProcess(ctx, c.Pid, now, childrenByPPID, namesByPID)
			metaCache[c.Pid] = meta
		}

		isSys, sysReason := AssessSafety(c.Pid, meta.name, meta.accessDenied)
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

	// Prune exited processes from the persistent CPU cache.
	for pid := range s.procs {
		if _, alive := metaCache[pid]; !alive {
			delete(s.procs, pid)
		}
	}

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

func (s *GopsutilScanner) inspectProcess(
	ctx context.Context,
	pid int32,
	now time.Time,
	childrenByPPID map[int32][]int32,
	namesByPID map[int32]string,
) procMeta {
	if pid <= 0 {
		return procMeta{
			name: "System Idle",
		}
	}

	p, ok := s.procs[pid]
	if !ok {
		var err error
		p, err = goprocess.NewProcessWithContext(ctx, pid)
		if err != nil {
			name := namesByPID[pid]
			if name == "" {
				name = fmt.Sprintf("pid-%d", pid)
			}
			return procMeta{
				name:         name,
				accessDenied: true,
			}
		}
		s.procs[pid] = p
	}

	meta := procMeta{
		childPIDs: collectDescendantPIDs(pid, childrenByPPID),
	}

	name, nameErr := p.NameWithContext(ctx)
	if nameErr != nil || name == "" {
		name = namesByPID[pid]
	}
	if name == "" {
		name = fmt.Sprintf("pid-%d", pid)
	}
	meta.name = name

	cmd, cmdErr := p.CmdlineWithContext(ctx)
	if cmdErr == nil {
		meta.cmdline = strings.TrimSpace(cmd)
	}

	exe, exeErr := p.ExeWithContext(ctx)
	if exeErr == nil {
		meta.exe = exe
	}
	if cwd, err := p.CwdWithContext(ctx); err == nil {
		meta.cwd = cwd
	}
	if user, err := p.UsernameWithContext(ctx); err == nil {
		meta.username = user
	}
	if cpu, err := p.CPUPercentWithContext(ctx); err == nil && cpu >= 0 {
		meta.cpuPercent = cpu
	}
	if mem, err := p.MemoryInfoWithContext(ctx); err == nil && mem != nil {
		meta.memoryRSS = mem.RSS
	}
	if ct, err := p.CreateTimeWithContext(ctx); err == nil && ct > 0 {
		meta.createTime = ct
		meta.uptime = now.Sub(time.UnixMilli(ct))
		if meta.uptime < 0 {
			meta.uptime = 0
		}
	}
	if ppid, err := p.PpidWithContext(ctx); err == nil {
		meta.ppid = ppid
		meta.parentName = namesByPID[ppid]
	}

	meta.accessDenied = detectAccessDenied(nameErr, cmdErr, exeErr, meta.cmdline, meta.exe)

	return meta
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

func detectAccessDenied(nameErr, cmdErr, exeErr error, cmdline, exe string) bool {
	if isAccessDeniedErr(nameErr) || isAccessDeniedErr(cmdErr) || isAccessDeniedErr(exeErr) {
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
	if os.IsPermission(err) || errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "access is denied") ||
		strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "operation not permitted")
}

func buildProcessTreeSnapshot(ctx context.Context) (map[int32][]int32, map[int32]string) {
	children := make(map[int32][]int32)
	names := make(map[int32]string)

	all, err := goprocess.ProcessesWithContext(ctx)
	if err != nil {
		return children, names
	}

	for _, p := range all {
		if name, err := p.NameWithContext(ctx); err == nil && name != "" {
			names[p.Pid] = name
		}
		if ppid, err := p.PpidWithContext(ctx); err == nil && ppid > 0 && ppid != p.Pid {
			children[ppid] = append(children[ppid], p.Pid)
		}
	}
	return children, names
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
