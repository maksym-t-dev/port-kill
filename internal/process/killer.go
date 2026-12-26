// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/maksym-t-dev/port-kill/internal/ports"
	goprocess "github.com/shirou/gopsutil/v4/process"
)

const treeGraceWindow = 300 * time.Millisecond

// KillMode defines how a target process should be terminated.
type KillMode int

const (
	// ModeGraceful sends SIGTERM (or terminates on Windows) and escalates if needed.
	ModeGraceful KillMode = iota
	// ModeForce immediately sends SIGKILL / TerminateProcess.
	ModeForce
	// ModeTree terminates all descendant processes bottom-up and then the root process.
	ModeTree
)

// KillOptions configures verified process termination for SafeKiller implementations.
type KillOptions struct {
	Mode               KillMode
	ExpectedCreateTime int64 // > 0 enforces fail-closed CreateTime check before signaling
}

// KillResult describes the outcome of a termination request.
type KillResult struct {
	PID         int32
	KilledCount int
	Err         error
}

// Killer abstracts process termination for testability.
type Killer interface {
	Kill(ctx context.Context, pid int32, mode KillMode) KillResult
}

// SafeKiller extends Killer with fail-closed PID-reuse verification via ExpectedCreateTime.
type SafeKiller interface {
	Killer
	KillWithOptions(ctx context.Context, pid int32, opts KillOptions) KillResult
}

var _ SafeKiller = (*OSKiller)(nil)

// OSKiller terminates real OS processes via gopsutil.
type OSKiller struct{}

// NewKiller creates a new OSKiller.
func NewKiller() *OSKiller {
	return &OSKiller{}
}

// Kill terminates pid (and optionally its child tree) using the requested mode.
func (k *OSKiller) Kill(ctx context.Context, pid int32, mode KillMode) KillResult {
	return k.KillWithOptions(ctx, pid, KillOptions{Mode: mode})
}

// KillWithOptions terminates pid while optionally enforcing an ExpectedCreateTime check.
func (k *OSKiller) KillWithOptions(ctx context.Context, pid int32, opts KillOptions) KillResult {
	if pid <= 0 {
		return KillResult{PID: pid, Err: fmt.Errorf("refusing to kill system PID %d", pid)}
	}
	if int(pid) == os.Getpid() {
		return KillResult{PID: pid, Err: errors.New("refusing to kill portkill itself")}
	}

	if opts.ExpectedCreateTime > 0 {
		if err := verifyProcessCreateTime(ctx, pid, opts.ExpectedCreateTime); err != nil {
			return KillResult{PID: pid, Err: normalizeKillErr(err)}
		}
	}

	if opts.Mode == ModeTree {
		count, err := killTreeWithExpected(ctx, pid, opts.ExpectedCreateTime)
		return KillResult{PID: pid, KilledCount: count, Err: normalizeKillErr(err)}
	}

	err := killSinglePlatform(ctx, pid, opts.Mode == ModeForce, opts.ExpectedCreateTime)
	if err != nil {
		return KillResult{PID: pid, Err: normalizeKillErr(err)}
	}
	return KillResult{PID: pid, KilledCount: 1}
}

func verifyProcessCreateTime(ctx context.Context, pid int32, expectedCreateTime int64) error {
	return verifyProcessCreateTimeWith(ctx, pid, expectedCreateTime, queryFreshCreateTime)
}

func verifyProcessCreateTimeWith(
	ctx context.Context,
	pid int32,
	expectedCreateTime int64,
	getCT func(context.Context, int32) (int64, error),
) error {
	if expectedCreateTime <= 0 {
		return nil
	}
	ct, err := getCT(ctx, pid)
	if err != nil {
		if isProcessNotFoundErr(err) {
			return err
		}
		return fmt.Errorf("refusing to kill PID %d: failed to verify process identity: %w", pid, err)
	}
	if ct <= 0 {
		return fmt.Errorf("refusing to kill PID %d: process start time unavailable", pid)
	}
	if ct != expectedCreateTime {
		return fmt.Errorf("refusing to kill PID %d: process identity mismatch (PID may have been reused)", pid)
	}
	return nil
}

func queryFreshCreateTime(ctx context.Context, pid int32) (int64, error) {
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		return 0, err
	}
	return p.CreateTimeWithContext(ctx)
}

func killSingle(ctx context.Context, pid int32, force bool) error {
	return killSinglePlatform(ctx, pid, force, 0)
}

func terminateSignalOnly(ctx context.Context, pid int32) error {
	return terminateSignalPlatform(ctx, pid, 0)
}

func isPIDRunning(ctx context.Context, pid int32) (bool, error) {
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		if isProcessNotFoundErr(err) {
			return false, nil
		}
		return false, err
	}
	return p.IsRunningWithContext(ctx)
}

type procTarget struct {
	pid        int32
	createTime int64
}

type treeKillOps struct {
	goos        string
	graceWindow time.Duration
	collectFn   func(context.Context, int32) []int32
	targets     []procTarget
	verifyCTFn  func(context.Context, int32, int64) error
	safetyFn    func(context.Context, int32) bool
	termFn      func(context.Context, int32) error
	runningFn   func(context.Context, int32) (bool, error)
	forceFn     func(context.Context, int32) error
}

func defaultTreeKillOps() treeKillOps {
	return treeKillOps{
		goos:        runtime.GOOS,
		graceWindow: treeGraceWindow,
		collectFn:   collectPostOrderPIDs,
		verifyCTFn:  verifyProcessCreateTime,
		safetyFn:    isProtectedDescendant,
		termFn: func(ctx context.Context, pid int32) error {
			return terminateSignalPlatform(ctx, pid, 0)
		},
		runningFn: isPIDRunning,
		forceFn: func(ctx context.Context, pid int32) error {
			return killSinglePlatform(ctx, pid, true, 0)
		},
	}
}

func killTree(ctx context.Context, rootPID int32) (int, error) {
	return killTreeWithExpected(ctx, rootPID, 0)
}

func killTreeWithExpected(ctx context.Context, rootPID int32, expectedCT int64) (int, error) {
	targets := collectPostOrderTargets(ctx, rootPID, expectedCT)
	if len(targets) == 0 {
		targets = []procTarget{{pid: rootPID, createTime: expectedCT}}
	}

	ctByPID := make(map[int32]int64, len(targets))
	for _, t := range targets {
		ctByPID[t.pid] = t.createTime
	}

	ops := defaultTreeKillOps()
	ops.targets = targets
	ops.termFn = func(ctx context.Context, pid int32) error {
		return terminateSignalPlatform(ctx, pid, ctByPID[pid])
	}
	ops.forceFn = func(ctx context.Context, pid int32) error {
		return killSinglePlatform(ctx, pid, true, ctByPID[pid])
	}
	return killTreeWithOps(ctx, rootPID, ops)
}

func killTreeWith(
	ctx context.Context,
	rootPID int32,
	collectFn func(context.Context, int32) []int32,
	killFn func(context.Context, int32, bool) error,
) (int, error) {
	ops := treeKillOps{
		goos:        "windows",
		graceWindow: 0,
		collectFn:   collectFn,
		forceFn: func(ctx context.Context, pid int32) error {
			return killFn(ctx, pid, true)
		},
	}
	return killTreeWithOps(ctx, rootPID, ops)
}

func killTreeWithOps(ctx context.Context, rootPID int32, ops treeKillOps) (int, error) {
	targets := ops.targets
	if len(targets) == 0 && ops.collectFn != nil {
		pids := ops.collectFn(ctx, rootPID)
		if len(pids) > 0 {
			targets = make([]procTarget, len(pids))
			for i, pid := range pids {
				targets[i] = procTarget{pid: pid}
			}
		}
	}
	if len(targets) == 0 {
		targets = []procTarget{{pid: rootPID}}
	}

	if ops.goos == "windows" || ops.termFn == nil {
		return killTreeDirect(ctx, rootPID, targets, ops)
	}
	return killTreeGracefulThenForce(ctx, rootPID, targets, ops)
}

func killTreeDirect(ctx context.Context, rootPID int32, targets []procTarget, ops treeKillOps) (int, error) {
	killed := 0
	var rootErr error

	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return killed, err
		}
		if t.pid <= 0 || int(t.pid) == os.Getpid() {
			continue
		}
		if t.pid != rootPID && ops.safetyFn != nil && ops.safetyFn(ctx, t.pid) {
			continue
		}
		if t.createTime > 0 && ops.verifyCTFn != nil {
			if err := ops.verifyCTFn(ctx, t.pid, t.createTime); err != nil {
				if t.pid == rootPID && !isProcessNotFoundErr(err) {
					rootErr = err
				}
				continue
			}
		}
		if err := ops.forceFn(ctx, t.pid); err != nil {
			if t.pid == rootPID && !isProcessNotFoundErr(err) {
				rootErr = err
			}
			continue
		}
		killed++
	}

	if killed == 0 && rootErr != nil {
		return 0, rootErr
	}
	return killed, rootErr
}

func killTreeGracefulThenForce(ctx context.Context, rootPID int32, targets []procTarget, ops treeKillOps) (int, error) {
	killed := 0
	var rootErr error
	var survivors []procTarget

	for _, t := range targets {
		if err := ctx.Err(); err != nil {
			return killed, err
		}
		if t.pid <= 0 || int(t.pid) == os.Getpid() {
			continue
		}
		if t.pid != rootPID && ops.safetyFn != nil && ops.safetyFn(ctx, t.pid) {
			continue
		}
		if t.createTime > 0 && ops.verifyCTFn != nil {
			if err := ops.verifyCTFn(ctx, t.pid, t.createTime); err != nil {
				if isProcessNotFoundErr(err) {
					continue
				}
				if t.pid == rootPID {
					rootErr = err
				}
				continue
			}
		}
		if err := ops.termFn(ctx, t.pid); err != nil {
			if isProcessNotFoundErr(err) {
				continue
			}
			if t.pid == rootPID {
				rootErr = err
			}
			continue
		}
		survivors = append(survivors, t)
	}

	if len(survivors) == 0 {
		if killed == 0 && rootErr != nil {
			return 0, rootErr
		}
		return killed, rootErr
	}

	if ops.graceWindow > 0 && ops.runningFn != nil {
		deadline := time.Now().Add(ops.graceWindow)
		for len(survivors) > 0 && time.Now().Before(deadline) {
			var stillRunning []procTarget
			for _, t := range survivors {
				running, runErr := ops.runningFn(ctx, t.pid)
				if runErr != nil || !running {
					killed++
					continue
				}
				if t.createTime > 0 && ops.verifyCTFn != nil {
					if err := ops.verifyCTFn(ctx, t.pid, t.createTime); err != nil {
						// Process exited or PID was reused/unverifiable; stop escalating.
						killed++
						continue
					}
				}
				stillRunning = append(stillRunning, t)
			}
			survivors = stillRunning
			if len(survivors) == 0 {
				break
			}
			select {
			case <-ctx.Done():
				return killed, ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}

	for _, t := range survivors {
		if err := ctx.Err(); err != nil {
			return killed, err
		}
		if t.pid != rootPID && ops.safetyFn != nil && ops.safetyFn(ctx, t.pid) {
			continue
		}
		if t.createTime > 0 && ops.verifyCTFn != nil {
			if err := ops.verifyCTFn(ctx, t.pid, t.createTime); err != nil {
				if isProcessNotFoundErr(err) {
					killed++
				} else if t.pid == rootPID {
					rootErr = err
				}
				continue
			}
		}
		if err := ops.forceFn(ctx, t.pid); err != nil {
			if isProcessNotFoundErr(err) {
				killed++
				continue
			}
			if t.pid == rootPID {
				rootErr = err
			}
			continue
		}
		killed++
	}

	if killed == 0 && rootErr != nil {
		return 0, rootErr
	}
	return killed, rootErr
}

func isProtectedDescendant(ctx context.Context, pid int32) bool {
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		if isProcessNotFoundErr(err) {
			return false
		}
		sys, _ := ports.AssessSafety(pid, "", true)
		return sys
	}
	name, nameErr := p.NameWithContext(ctx)
	cmdline, cmdErr := p.CmdlineWithContext(ctx)
	exe, exeErr := p.ExeWithContext(ctx)
	accessDenied := isProcessAccessDeniedErr(nameErr) ||
		isProcessAccessDeniedErr(cmdErr) ||
		isProcessAccessDeniedErr(exeErr) ||
		(nameErr != nil && (cmdErr != nil || (cmdline == "" && exe == ""))) ||
		(name == "" && cmdErr != nil && exeErr != nil)
	sys, _ := ports.AssessSafetyWithExe(pid, name, exe, accessDenied)
	return sys
}

func isProcessAccessDeniedErr(err error) bool {
	if err == nil {
		return false
	}
	if isOSPermissionErr(err) || os.IsPermission(err) || errors.Is(err, os.ErrPermission) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "access is denied") ||
		strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "operation not permitted")
}

func isProcessNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if isOSNotFoundErr(err) || errors.Is(err, os.ErrProcessDone) || errors.Is(err, goprocess.ErrorProcessNotRunning) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found") ||
		strings.Contains(msg, "process already finished") ||
		strings.Contains(msg, "process does not exist") ||
		strings.Contains(msg, "no such process") ||
		strings.Contains(msg, "not running")
}

// collectPostOrderPIDs returns descendants before their parents so child processes
// do not get orphaned when the parent exits, filtering out PID-reused ancestors/siblings.
func collectPostOrderPIDs(ctx context.Context, rootPID int32) []int32 {
	targets := collectPostOrderTargets(ctx, rootPID, 0)
	pids := make([]int32, len(targets))
	for i, t := range targets {
		pids[i] = t.pid
	}
	return pids
}

func collectPostOrderTargets(ctx context.Context, rootPID int32, expectedRootCT int64) []procTarget {
	procCache := make(map[int32]*goprocess.Process)
	listPPIDs := func(ctx context.Context) (map[int32][]int32, error) {
		all, err := goprocess.ProcessesWithContext(ctx)
		if err != nil {
			return nil, err
		}
		childrenMap := make(map[int32][]int32)
		for _, p := range all {
			if p == nil {
				continue
			}
			procCache[p.Pid] = p
			if ppid, err := p.PpidWithContext(ctx); err == nil && ppid > 0 && ppid != p.Pid {
				childrenMap[ppid] = append(childrenMap[ppid], p.Pid)
			}
		}
		return childrenMap, nil
	}
	getCT := func(ctx context.Context, pid int32) (int64, error) {
		if pid == rootPID {
			return queryFreshCreateTime(ctx, pid)
		}
		if p, ok := procCache[pid]; ok && p != nil {
			if ct, err := p.CreateTimeWithContext(ctx); err == nil && ct > 0 {
				return ct, nil
			}
		}
		return queryFreshCreateTime(ctx, pid)
	}
	return collectPostOrderTargetsWith(ctx, rootPID, expectedRootCT, listPPIDs, getCT)
}

func collectPostOrderPIDsWith(
	ctx context.Context,
	rootPID int32,
	listPPIDs func(context.Context) (map[int32][]int32, error),
	getCreateTime func(context.Context, int32) (int64, error),
) []int32 {
	targets := collectPostOrderTargetsWith(ctx, rootPID, 0, listPPIDs, getCreateTime)
	if len(targets) == 0 {
		return nil
	}
	pids := make([]int32, len(targets))
	for i, t := range targets {
		pids[i] = t.pid
	}
	return pids
}

func collectPostOrderTargetsWith(
	ctx context.Context,
	rootPID int32,
	expectedRootCT int64,
	listPPIDs func(context.Context) (map[int32][]int32, error),
	getCreateTime func(context.Context, int32) (int64, error),
) []procTarget {
	if rootPID <= 0 {
		return nil
	}

	rootCT, err := getCreateTime(ctx, rootPID)
	if err != nil || rootCT <= 0 {
		// Fail closed on tree traversal when root creation time cannot be confirmed.
		return []procTarget{{pid: rootPID, createTime: expectedRootCT}}
	}
	if expectedRootCT > 0 && rootCT != expectedRootCT {
		// Root identity mismatch; do not traverse descendants.
		return []procTarget{{pid: rootPID, createTime: expectedRootCT}}
	}

	childrenMap, err := listPPIDs(ctx)
	if err != nil {
		return []procTarget{{pid: rootPID, createTime: rootCT}}
	}

	visited := make(map[int32]bool)
	var postOrder []procTarget

	var walk func(pid int32, parentCT int64)
	walk = func(pid int32, parentCT int64) {
		if visited[pid] {
			return
		}
		visited[pid] = true
		for _, child := range childrenMap[pid] {
			if ctx.Err() != nil {
				break
			}
			if child <= 0 || visited[child] || int(child) == os.Getpid() {
				continue
			}
			childCT, ctErr := getCreateTime(ctx, child)
			if ctErr != nil || childCT <= 0 || childCT+1000 < rootCT || childCT+1000 < parentCT {
				// Reject unverified or older processes that likely inherited a recycled PID.
				continue
			}
			walk(child, childCT)
		}
		postOrder = append(postOrder, procTarget{pid: pid, createTime: parentCT})
	}

	walk(rootPID, rootCT)
	return postOrder
}

func normalizeKillErr(err error) error {
	if err == nil {
		return nil
	}
	if isOSPermissionErr(err) {
		hint := "sudo"
		if runtime.GOOS == "windows" {
			hint = "Run as Administrator"
		}
		return fmt.Errorf("permission denied (%s)", hint)
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "access is denied") || strings.Contains(msg, "operation not permitted") || strings.Contains(msg, "permission denied") {
		hint := "sudo"
		if runtime.GOOS == "windows" {
			hint = "Run as Administrator"
		}
		return fmt.Errorf("permission denied (%s)", hint)
	}
	return err
}
