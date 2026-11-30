// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Maksym (maksym-t-dev)
// See LICENSE and NOTICE for license details and additional terms.

package process

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	goprocess "github.com/shirou/gopsutil/v4/process"
)

func TestHelperProcess(t *testing.T) {
	if os.Getenv("PORTKILL_HELPER_PARENT") == "1" {
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		child := exec.Command(exe, "-test.run=^TestHelperProcess$")
		child.Env = append(os.Environ(), "PORTKILL_HELPER_PARENT=", "PORTKILL_HELPER_SLEEP=1")
		if err := child.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Println("READY")
		_ = child.Wait()
		// Exit immediately once the child dies (mimics npm/go run wrappers).
		os.Exit(0)
	}
	if os.Getenv("PORTKILL_HELPER_SLEEP") != "1" {
		return
	}
	time.Sleep(30 * time.Second)
	os.Exit(0)
}

func TestKillerRefusesSelfAndSystemPID(t *testing.T) {
	k := NewKiller()
	ctx := context.Background()

	if res := k.Kill(ctx, 0, ModeGraceful); res.Err == nil {
		t.Fatal("expected error when attempting to kill PID 0")
	}
	if res := k.Kill(ctx, int32(os.Getpid()), ModeForce); res.Err == nil {
		t.Fatal("expected error when attempting to kill self PID")
	}
}

func TestKillerTerminatesSubprocess(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), "PORTKILL_HELPER_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}

	pid := int32(cmd.Process.Pid)
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	k := NewKiller()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	res := k.Kill(ctx, pid, ModeGraceful)
	if res.Err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("Kill failed: %v", res.Err)
	}

	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("helper process did not exit after Kill")
	}
}

func TestKillTreeIgnoresAlreadyExitedRoot(t *testing.T) {
	tests := []struct {
		name       string
		order      []int32
		rootErr    error
		wantKilled int
		wantErr    bool
	}{
		{
			name:       "root already exited with ErrorProcessNotRunning after child killed",
			order:      []int32{2002, 1001},
			rootErr:    goprocess.ErrorProcessNotRunning,
			wantKilled: 1,
			wantErr:    false,
		},
		{
			name:       "root already exited with os.ErrProcessDone after child killed",
			order:      []int32{2002, 1001},
			rootErr:    os.ErrProcessDone,
			wantKilled: 1,
			wantErr:    false,
		},
		{
			name:       "root already exited with not found error",
			order:      []int32{2002, 2003, 1001},
			rootErr:    errors.New("process not found"),
			wantKilled: 2,
			wantErr:    false,
		},
		{
			name:       "root already exited with process already finished",
			order:      []int32{2002, 1001},
			rootErr:    errors.New("os: process already finished"),
			wantKilled: 1,
			wantErr:    false,
		},
		{
			name:       "root already dead with no children",
			order:      []int32{1001},
			rootErr:    goprocess.ErrorProcessNotRunning,
			wantKilled: 0,
			wantErr:    false,
		},
		{
			name:       "root permission denied is still reported after child killed",
			order:      []int32{2002, 1001},
			rootErr:    errors.New("access is denied"),
			wantKilled: 1,
			wantErr:    true,
		},
		{
			name:       "root permission denied with no children is reported",
			order:      []int32{1001},
			rootErr:    errors.New("operation not permitted"),
			wantKilled: 0,
			wantErr:    true,
		},
	}

	ctx := context.Background()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			collectFn := func(context.Context, int32) []int32 {
				return tc.order
			}
			killFn := func(_ context.Context, pid int32, _ bool) error {
				if pid == 1001 {
					return tc.rootErr
				}
				return nil
			}

			gotKilled, err := killTreeWith(ctx, 1001, collectFn, killFn)
			if (err != nil) != tc.wantErr {
				t.Fatalf("killTreeWith() error = %v, wantErr %v", err, tc.wantErr)
			}
			if gotKilled != tc.wantKilled {
				t.Fatalf("killTreeWith() killed = %d, want %d", gotKilled, tc.wantKilled)
			}
		})
	}
}

func TestKillerTreeModeWhenParentExitsAfterChild(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), "PORTKILL_HELPER_PARENT=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper parent: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			if sc.Text() == "READY" {
				ready <- true
				return
			}
		}
		ready <- false
	}()

	select {
	case ok := <-ready:
		if !ok {
			_ = cmd.Process.Kill()
			t.Fatal("helper parent exited before signaling READY")
		}
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("timed out waiting for helper parent READY signal")
	}

	k := NewKiller()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	res := k.Kill(ctx, int32(cmd.Process.Pid), ModeTree)
	if res.Err != nil {
		_ = cmd.Process.Kill()
		t.Fatalf("Kill(ModeTree) returned unexpected error: %v", res.Err)
	}
	if res.KilledCount < 1 {
		t.Fatalf("expected at least 1 killed process, got %d", res.KilledCount)
	}

	select {
	case <-waitDone:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("helper parent did not exit after Kill(ModeTree)")
	}
}

func TestSafeKillerVerifiesExpectedCreateTime(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestHelperProcess$")
	cmd.Env = append(os.Environ(), "PORTKILL_HELPER_SLEEP=1")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
	}()

	pid := int32(cmd.Process.Pid)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	p, err := goprocess.NewProcessWithContext(ctx, pid)
	if err != nil {
		t.Fatalf("NewProcessWithContext: %v", err)
	}
	actualCT, err := p.CreateTimeWithContext(ctx)
	if err != nil || actualCT <= 0 {
		t.Skipf("CreateTimeWithContext unavailable on this environment: ct=%d err=%v", actualCT, err)
	}

	k := NewKiller()
	// Mismatched create time must fail closed and leave helper running.
	res := k.KillWithOptions(ctx, pid, KillOptions{
		Mode:               ModeGraceful,
		ExpectedCreateTime: actualCT - 5000,
	})
	if res.Err == nil {
		t.Fatal("expected ExpectedCreateTime mismatch to fail closed")
	}

	running, runErr := p.IsRunningWithContext(ctx)
	if runErr != nil || !running {
		t.Fatalf("process should still be alive after mismatch refusal (running=%v, err=%v)", running, runErr)
	}

	// Matching create time must terminate cleanly.
	res = k.KillWithOptions(ctx, pid, KillOptions{
		Mode:               ModeGraceful,
		ExpectedCreateTime: actualCT,
	})
	if res.Err != nil {
		t.Fatalf("KillWithOptions with matching CreateTime failed: %v", res.Err)
	}
	_ = cmd.Wait()
}

func TestCollectPostOrderPIDsFiltersOlderAndUnverifiedChildren(t *testing.T) {
	ctx := context.Background()
	const rootPID = int32(100)
	const rootCT = int64(50_000)

	listPPIDs := func(_ context.Context) (map[int32][]int32, error) {
		return map[int32][]int32{
			100: {200, 201, 202},
			200: {300},
		}, nil
	}
	getCT := func(_ context.Context, pid int32) (int64, error) {
		switch pid {
		case 100:
			return rootCT, nil
		case 200:
			return rootCT + 50, nil
		case 300:
			return rootCT + 100, nil
		case 201:
			return rootCT - 5000, nil // older reused PID (>1s older than root)
		case 202:
			return 0, errors.New("access denied") // unverified child
		default:
			return 0, nil
		}
	}

	got := collectPostOrderPIDsWith(ctx, rootPID, listPPIDs, getCT)
	if len(got) != 3 || got[0] != 300 || got[1] != 200 || got[2] != 100 {
		t.Fatalf("unexpected filtered post-order PIDs: %v", got)
	}

	// Unverified root creation time must NOT traverse descendants.
	noRootCT := func(_ context.Context, pid int32) (int64, error) {
		if pid == rootPID {
			return 0, nil
		}
		return rootCT + 10, nil
	}
	gotNoRoot := collectPostOrderPIDsWith(ctx, rootPID, listPPIDs, noRootCT)
	if len(gotNoRoot) != 1 || gotNoRoot[0] != rootPID {
		t.Fatalf("expected only rootPID when root create time is unavailable, got %v", gotNoRoot)
	}
}

func TestKillTreeSkipsProtectedAndEscalatesUnixSurvivors(t *testing.T) {
	ctx := context.Background()
	var termCalls, forceCalls []int32

	ops := treeKillOps{
		goos:        "linux",
		graceWindow: 60 * time.Millisecond,
		collectFn: func(_ context.Context, _ int32) []int32 {
			return []int32{200, 201, 100} // 201 protected, 200 stubborn, 100 exits cleanly
		},
		safetyFn: func(_ context.Context, pid int32) bool {
			return pid == 201
		},
		termFn: func(_ context.Context, pid int32) error {
			termCalls = append(termCalls, pid)
			return nil
		},
		runningFn: func(_ context.Context, pid int32) (bool, error) {
			return pid == 200, nil // only 200 survives SIGTERM
		},
		forceFn: func(_ context.Context, pid int32) error {
			forceCalls = append(forceCalls, pid)
			return nil
		},
	}

	killed, err := killTreeWithOps(ctx, 100, ops)
	if err != nil {
		t.Fatalf("killTreeWithOps unexpected error: %v", err)
	}
	if killed != 2 {
		t.Fatalf("expected 2 killed processes (100 + 200, skipping protected 201), got %d", killed)
	}
	if len(termCalls) != 2 || termCalls[0] != 200 || termCalls[1] != 100 {
		t.Fatalf("unexpected SIGTERM targets: %v", termCalls)
	}
	if len(forceCalls) != 1 || forceCalls[0] != 200 {
		t.Fatalf("expected SIGKILL only for survivor 200, got %v", forceCalls)
	}
}
