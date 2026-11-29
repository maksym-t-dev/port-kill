package process

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	goprocess "github.com/shirou/gopsutil/v4/process"
)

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

// OSKiller terminates real OS processes via gopsutil.
type OSKiller struct{}

// NewKiller creates a new OSKiller.
func NewKiller() *OSKiller {
	return &OSKiller{}
}

// Kill terminates pid (and optionally its child tree) using the requested mode.
func (k *OSKiller) Kill(ctx context.Context, pid int32, mode KillMode) KillResult {
	if pid <= 0 {
		return KillResult{PID: pid, Err: fmt.Errorf("refusing to kill system PID %d", pid)}
	}
	if int(pid) == os.Getpid() {
		return KillResult{PID: pid, Err: errors.New("refusing to kill portkill itself")}
	}

	if mode == ModeTree {
		count, err := killTree(ctx, pid)
		return KillResult{PID: pid, KilledCount: count, Err: normalizeKillErr(err)}
	}

	err := killSingle(ctx, pid, mode == ModeForce)
	if err != nil {
		return KillResult{PID: pid, Err: normalizeKillErr(err)}
	}
	return KillResult{PID: pid, KilledCount: 1}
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

func killTree(ctx context.Context, rootPID int32) (int, error) {
	return killTreeWith(ctx, rootPID, collectPostOrderPIDs, killSingle)
}

func killTreeWith(
	ctx context.Context,
	rootPID int32,
	collectFn func(context.Context, int32) []int32,
	killFn func(context.Context, int32, bool) error,
) (int, error) {
	order := collectFn(ctx, rootPID)
	if len(order) == 0 {
		order = []int32{rootPID}
	}

	killed := 0
	var rootErr error

	for _, pid := range order {
		if pid <= 0 || int(pid) == os.Getpid() {
			continue
		}
		err := killFn(ctx, pid, true)
		if err != nil {
			if pid == rootPID && !isProcessNotFoundErr(err) {
				rootErr = err
			}
			// Ignore already-exited processes during tree cleanup.
			continue
		}
		killed++
	}

	if killed == 0 && rootErr != nil {
		return 0, rootErr
	}
	return killed, rootErr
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
// do not get orphaned when the parent exits.
func collectPostOrderPIDs(ctx context.Context, rootPID int32) []int32 {
	childrenMap := make(map[int32][]int32)
	if all, err := goprocess.ProcessesWithContext(ctx); err == nil {
		for _, p := range all {
			if ppid, err := p.PpidWithContext(ctx); err == nil && ppid > 0 && ppid != p.Pid {
				childrenMap[ppid] = append(childrenMap[ppid], p.Pid)
			}
		}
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
