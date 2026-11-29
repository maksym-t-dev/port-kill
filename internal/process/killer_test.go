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
