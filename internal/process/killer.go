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
		count, err := killTree(ctx, pid)
		return KillResult{PID: pid, KilledCount: count, Err: normalizeKillErr(err)}
	}

	err := killSingle(ctx, pid, opts.Mode == ModeForce)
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
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		return err
	}

	if force || runtime.GOOS == "windows" {
		if err := p.KillWithContext(ctx); err != nil {
			// Fallback to stdlib os.FindProcess if gopsutil returns an error.
			if proc, findErr := os.FindProcess(int(pid)); findErr == nil {
				return proc.Kill()
			}
			return err
		}
		return nil
	}

	// Unix graceful path: SIGTERM, wait briefly, escalate to SIGKILL if stuck.
	if err := p.TerminateWithContext(ctx); err != nil {
		return err
	}

	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		running, runErr := p.IsRunningWithContext(ctx)
		if runErr != nil || !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(60 * time.Millisecond):
		}
	}

	if err := p.KillWithContext(ctx); err != nil && !isProcessNotFoundErr(err) {
		return err
	}
	return nil
}

func terminateSignalOnly(ctx context.Context, pid int32) error {
	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		return err
	}
	return p.TerminateWithContext(ctx)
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

type treeKillOps struct {
	goos        string
	graceWindow time.Duration
	collectFn   func(context.Context, int32) []int32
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
		safetyFn:    isProtectedDescendant,
		termFn:      terminateSignalOnly,
		runningFn:   isPIDRunning,
		forceFn: func(ctx context.Context, pid int32) error {
			return killSingle(ctx, pid, true)
		},
	}
}

func killTree(ctx context.Context, rootPID int32) (int, error) {
	return killTreeWithOps(ctx, rootPID, defaultTreeKillOps())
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
	order := ops.collectFn(ctx, rootPID)
	if len(order) == 0 {
		order = []int32{rootPID}
	}

	if ops.goos == "windows" || ops.termFn == nil {
		return killTreeDirect(ctx, rootPID, order, ops)
	}
	return killTreeGracefulThenForce(ctx, rootPID, order, ops)
}

func killTreeDirect(ctx context.Context, rootPID int32, order []int32, ops treeKillOps) (int, error) {
	killed := 0
	var rootErr error

	for _, pid := range order {
		if err := ctx.Err(); err != nil {
			return killed, err
		}
		if pid <= 0 || int(pid) == os.Getpid() {
			continue
		}
		if pid != rootPID && ops.safetyFn != nil && ops.safetyFn(ctx, pid) {
			continue
		}
		if err := ops.forceFn(ctx, pid); err != nil {
			if pid == rootPID && !isProcessNotFoundErr(err) {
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

func killTreeGracefulThenForce(ctx context.Context, rootPID int32, order []int32, ops treeKillOps) (int, error) {
	killed := 0
	var rootErr error
	var survivors []int32

	for _, pid := range order {
		if err := ctx.Err(); err != nil {
			return killed, err
		}
		if pid <= 0 || int(pid) == os.Getpid() {
			continue
		}
		if pid != rootPID && ops.safetyFn != nil && ops.safetyFn(ctx, pid) {
			continue
		}
		if err := ops.termFn(ctx, pid); err != nil {
			if isProcessNotFoundErr(err) {
				continue
			}
			if pid == rootPID {
				rootErr = err
			}
			continue
		}
		survivors = append(survivors, pid)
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
			var stillRunning []int32
			for _, pid := range survivors {
				running, runErr := ops.runningFn(ctx, pid)
				if runErr != nil || !running {
					killed++
					continue
				}
				stillRunning = append(stillRunning, pid)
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

	for _, pid := range survivors {
		if err := ctx.Err(); err != nil {
			return killed, err
		}
		if err := ops.forceFn(ctx, pid); err != nil {
			if isProcessNotFoundErr(err) {
				killed++
				continue
			}
			if pid == rootPID {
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
	_, cmdErr := p.CmdlineWithContext(ctx)
	accessDenied := isProcessAccessDeniedErr(nameErr) || isProcessAccessDeniedErr(cmdErr)
	sys, _ := ports.AssessSafety(pid, name, accessDenied)
	return sys
}

func isProcessAccessDeniedErr(err error) bool {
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

func isProcessNotFoundErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrProcessDone) || errors.Is(err, goprocess.ErrorProcessNotRunning) {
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
	return collectPostOrderPIDsWith(ctx, rootPID, listPPIDs, getCT)
}

func collectPostOrderPIDsWith(
	ctx context.Context,
	rootPID int32,
	listPPIDs func(context.Context) (map[int32][]int32, error),
	getCreateTime func(context.Context, int32) (int64, error),
) []int32 {
	if rootPID <= 0 {
		return nil
	}

	rootCT, err := getCreateTime(ctx, rootPID)
	if err != nil || rootCT <= 0 {
		// Fail closed on tree traversal when root creation time cannot be confirmed.
		return []int32{rootPID}
	}

	childrenMap, err := listPPIDs(ctx)
	if err != nil {
		return []int32{rootPID}
	}

	visited := make(map[int32]bool)
	var postOrder []int32

	var walk func(pid int32)
	walk = func(pid int32) {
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
			if ctErr != nil || childCT <= 0 || childCT+1000 < rootCT {
				// Reject unverified or older processes that likely inherited a recycled PID.
				continue
			}
			walk(child)
		}
		postOrder = append(postOrder, pid)
	}

	walk(rootPID)
	return postOrder
}

func normalizeKillErr(err error) error {
	if err == nil {
		return nil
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
